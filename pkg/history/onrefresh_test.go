package history

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/hivecommons/dibs/pkg/registry"
)

// refreshAsyncOutcome runs one RefreshAsync pass against handler and returns
// the errors passed to OnRefresh and whether the pass logged a failure. Logf
// runs after OnRefresh, so a logged failure means the hook has already had
// its chance to fire.
func refreshAsyncOutcome(t *testing.T, handler http.HandlerFunc) (hook []error, logged bool) {
	t.Helper()
	srv := httptest.NewServer(handler)
	defer srv.Close()
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	refreshed := make(chan error, 4)
	logs := make(chan string, 4)
	b := &Backfiller{
		Store: st, BaseURL: srv.URL, Client: srv.Client(), Now: fixedNow,
		Logf:      func(f string, a ...any) { logs <- fmt.Sprintf(f, a...) },
		OnRefresh: func(err error) { refreshed <- err },
	}
	b.RefreshAsync([]registry.RepoProfile{{RepoID: "org/repo"}})
	select {
	case err := <-refreshed:
		hook = append(hook, err)
		select {
		case <-logs:
			logged = true
		case <-time.After(50 * time.Millisecond):
		}
	case <-logs:
		logged = true
	case <-time.After(5 * time.Second):
		t.Fatal("RefreshAsync neither reported nor logged")
	}
	// Let the goroutine finish writing under t.TempDir before cleanup.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		busy := b.active["org/repo"]
		b.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return hook, logged
}

func TestRefreshAsyncReportsSuccessToOnRefresh(t *testing.T) {
	hook, logged := refreshAsyncOutcome(t, func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{})
	})
	if len(hook) != 1 || hook[0] != nil {
		t.Fatalf("OnRefresh calls = %v, want one nil", hook)
	}
	if logged {
		t.Fatal("successful backfill logged a failure")
	}
}

func TestRefreshAsyncReportsFailureToOnRefresh(t *testing.T) {
	hook, logged := refreshAsyncOutcome(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	if len(hook) != 1 || hook[0] == nil {
		t.Fatalf("OnRefresh calls = %v, want one error", hook)
	}
	if !logged {
		t.Fatal("failed backfill was not logged")
	}
}

func TestRefreshAsyncDoesNotReportRateLimitSkip(t *testing.T) {
	reset := fixedNow().Add(time.Hour)
	hook, logged := refreshAsyncOutcome(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
		w.WriteHeader(http.StatusForbidden)
	})
	if len(hook) != 0 {
		t.Fatalf("OnRefresh called on a rate-limit skip: %v", hook)
	}
	if !logged {
		t.Fatal("rate-limit skip was not logged")
	}
}
