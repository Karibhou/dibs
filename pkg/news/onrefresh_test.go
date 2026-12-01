package news

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hivecommons/dibs/pkg/history"
	"github.com/hivecommons/dibs/pkg/registry"
)

// outcomeFetcher returns err from every fetch and, when limitOnFetch is set,
// trips its rate limit during the fetch the way history.Backfiller does on a
// GitHub 403/429.
type outcomeFetcher struct {
	err          error
	limitOnFetch bool
	limited      atomic.Bool
}

func (f *outcomeFetcher) FetchMergedPullRequests(context.Context, string) ([]history.MergedPullRequest, error) {
	if f.limitOnFetch {
		f.limited.Store(true)
	}
	return nil, f.err
}

func (f *outcomeFetcher) RateLimited() bool { return f.limited.Load() }

func refreshAsyncHookCalls(t *testing.T, f *outcomeFetcher) []error {
	t.Helper()
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	g := NewGenerator(st, f, nil)
	g.Now = newsNow
	g.Logf = t.Logf
	var (
		mu    sync.Mutex
		calls []error
	)
	g.OnRefresh = func(err error) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, err)
	}
	g.RefreshAsync([]registry.RepoProfile{{RepoID: "org/repo"}})
	g.waitIdle()
	mu.Lock()
	defer mu.Unlock()
	return calls
}

func TestRefreshAsyncReportsSuccessToOnRefresh(t *testing.T) {
	calls := refreshAsyncHookCalls(t, &outcomeFetcher{})
	if len(calls) != 1 || calls[0] != nil {
		t.Fatalf("OnRefresh calls = %v, want one nil", calls)
	}
}

func TestRefreshAsyncReportsFailureToOnRefresh(t *testing.T) {
	boom := errors.New("github returned status 500")
	calls := refreshAsyncHookCalls(t, &outcomeFetcher{err: boom})
	if len(calls) != 1 || !errors.Is(calls[0], boom) {
		t.Fatalf("OnRefresh calls = %v, want one %v", calls, boom)
	}
}

func TestRefreshAsyncDoesNotReportRateLimitSkip(t *testing.T) {
	calls := refreshAsyncHookCalls(t, &outcomeFetcher{err: errors.New("skip repo"), limitOnFetch: true})
	if len(calls) != 0 {
		t.Fatalf("OnRefresh called on a rate-limit skip: %v", calls)
	}
}
