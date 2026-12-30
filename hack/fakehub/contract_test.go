package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/hivecommons/dibs/pkg/auth"
	"github.com/hivecommons/dibs/pkg/registry"
)

// Parity checks between the recorded hub responses and what Dibs decodes.
// If the hub renames or drops a field, re-recording the fixtures makes these
// fail instead of Dibs silently decoding zero values.
//
// The key sets below state the producer's contract explicitly
// (hivecommons/hive: dibsRepoEntry in src/pkg/hub/saas_hives_api.go,
// handleSaaSWhoami in src/pkg/hub/saas_auth.go) rather than deriving it from
// Dibs' own structs. RepoProfile and Identity also decode Dibs-local fields
// (symbol, topics, acceptingIdeas, appetite, passedIdeas; admin) that the hub
// must never send: a hub-fed acceptingIdeas would flip a repo's ideas opt-in
// and a hub-fed admin flag would grant it, both silently, so a key outside
// these sets fails the gate instead of decoding into local state.

// hubRepoKeys are every key the hub may send in a feed entry.
// hubRepoRequired are the ones the hub always sends non-empty; description
// and contributeURL are omitempty on the hub (contributeURL is empty when a
// hive has no public base; Dibs fills empty descriptions itself).
var (
	hubRepoKeys     = []string{"repoID", "hiveID", "owner", "description", "contributeURL"}
	hubRepoRequired = []string{"repoID", "hiveID", "owner"}
)

// hubWhoamiKeys are every key the hub sends in a whoami response; the
// producer marshals a fixed map, so all four are always present, and only
// username is guaranteed non-empty.
var hubWhoamiKeys = []string{"username", "display_name", "email", "avatar_url"}

func keySet(keys []string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}

func jsonFields(t reflect.Type) map[string]bool {
	m := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		name := strings.Split(t.Field(i).Tag.Get("json"), ",")[0]
		if name != "" && name != "-" {
			m[name] = true
		}
	}
	return m
}

func TestFixtures_KeysMatchHubContract(t *testing.T) {
	var repos []map[string]any
	raw, err := os.ReadFile("testdata/dibs-repos.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &repos); err != nil || len(repos) == 0 {
		t.Fatalf("repos fixture: %v (%d entries)", err, len(repos))
	}
	known := keySet(hubRepoKeys)
	for _, r := range repos {
		for k := range r {
			if !known[k] {
				t.Errorf("hub sends repo key %q outside the hub contract; if the hub grew it, decode it in RepoProfile deliberately and add it to hubRepoKeys", k)
			}
		}
		for _, k := range hubRepoRequired {
			if s, _ := r[k].(string); s == "" {
				t.Errorf("hub repo %v lacks %q", r["repoID"], k)
			}
		}
	}
	// The mirror check: every hub-fed key must still decode. If Dibs renames
	// or drops a struct field, this fails instead of the hub's value silently
	// decoding to a zero value.
	decodable := jsonFields(reflect.TypeOf(registry.RepoProfile{}))
	for _, k := range hubRepoKeys {
		if !decodable[k] {
			t.Errorf("hub feeds repo key %q that registry.RepoProfile does not decode", k)
		}
	}

	var who map[string]any
	raw, err = os.ReadFile("testdata/whoami.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &who); err != nil {
		t.Fatal(err)
	}
	knownID := keySet(hubWhoamiKeys)
	for k := range who {
		if !knownID[k] {
			t.Errorf("hub sends whoami key %q outside the hub contract; if the hub grew it, decode it in Identity deliberately and add it to hubWhoamiKeys", k)
		}
	}
	for _, k := range hubWhoamiKeys {
		if _, ok := who[k]; !ok {
			t.Errorf("whoami fixture lacks %q", k)
		}
	}
	if who["username"] == nil || who["username"] == "" {
		t.Error("whoami fixture has no username")
	}
	decodableID := jsonFields(reflect.TypeOf(auth.Identity{}))
	for _, k := range hubWhoamiKeys {
		if !decodableID[k] {
			t.Errorf("hub feeds whoami key %q that auth.Identity does not decode", k)
		}
	}
}

// The placeholders hack/record-hub-fixtures.sh rewrites every identifying
// field to. Keep them in sync with that script's jq programs: a recording
// that bypassed the script leaves a real value here and fails the test.
var (
	whoamiPlaceholders = map[string]string{
		"username":     "user",
		"display_name": "Recorded User",
		"email":        "user@example.com",
		"avatar_url":   "https://github.com/user.png",
	}
	// Feed owners become "user" for the session user's entries (whoami's
	// username placeholder) and owner-<n> for everyone else's; hiveIDs all
	// become hive-<n>.
	ownerPlaceholderRe  = regexp.MustCompile(`^(user|owner-[0-9]+)$`)
	hiveIDPlaceholderRe = regexp.MustCompile(`^hive-[0-9]+$`)
)

// TestFixtures_Anonymised keeps the recording workflow's anonymisation rule
// (#835: no real user, email, avatar or hive names in the repository)
// structural on both endpoints. Every whoami field identifies the session
// user, and every feed entry carries an owner login and a hiveID, so
// hack/record-hub-fixtures.sh rewrites all of them — plus the contributeURL
// hive host — to placeholders as it records, and this fails a recording that
// bypassed the script. repoID, description and the contributeURL path carry
// public repo content the script keeps verbatim; review those in the diff
// before committing a re-record.
func TestFixtures_Anonymised(t *testing.T) {
	raw, err := os.ReadFile("testdata/whoami.json")
	if err != nil {
		t.Fatal(err)
	}
	var who map[string]any
	if err := json.Unmarshal(raw, &who); err != nil {
		t.Fatal(err)
	}
	for k, want := range whoamiPlaceholders {
		if got, _ := who[k].(string); got != want {
			t.Errorf("whoami %s = %q, want the script's placeholder %q; real values must not land in the repo", k, got, want)
		}
	}

	raw, err = os.ReadFile("testdata/dibs-repos.json")
	if err != nil {
		t.Fatal(err)
	}
	var repos []map[string]any
	if err := json.Unmarshal(raw, &repos); err != nil {
		t.Fatal(err)
	}
	for _, r := range repos {
		if owner, _ := r["owner"].(string); !ownerPlaceholderRe.MatchString(owner) {
			t.Errorf("repo %v owner %q is not a placeholder; the script rewrites owner logins (the session user's entries to %q, everyone else's to owner-<n>)", r["repoID"], owner, whoamiPlaceholders["username"])
		}
		if hiveID, _ := r["hiveID"].(string); !hiveIDPlaceholderRe.MatchString(hiveID) {
			t.Errorf("repo %v hiveID %q is not a hive-<n> placeholder; real hive names must not land in the repo", r["repoID"], hiveID)
		}
		if cu, _ := r["contributeURL"].(string); cu != "" {
			u, err := url.Parse(cu)
			if err != nil || !strings.HasSuffix(u.Host, ".example.com") {
				t.Errorf("repo %v contributeURL %q is not on a *.example.com placeholder host; the script moves it to the matching placeholder hive host", r["repoID"], cu)
			}
		}
	}
}

func TestFixtures_DecodeThroughClients(t *testing.T) {
	whoami, err := os.ReadFile("testdata/whoami.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case auth.WhoAmIPath:
			_, _ = w.Write(whoami)
		case registry.ReposPath:
			_, _ = w.Write(reposFixture)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	id, err := (&auth.HTTPHubClient{BaseURL: srv.URL, Client: srv.Client()}).WhoAmI(context.Background(), "x")
	if err != nil {
		t.Fatalf("WhoAmI: %v", err)
	}
	repos, err := (&registry.HTTPHubClient{BaseURL: srv.URL, Client: srv.Client(), GitHubAPI: srv.URL}).ListRepos(context.Background())
	if err != nil {
		t.Fatalf("ListRepos: %v", err)
	}
	if len(repos) == 0 {
		t.Fatal("no repos decoded")
	}
	for _, rp := range repos {
		if rp.RepoID == "" || rp.HiveID == "" || rp.Owner == "" {
			t.Errorf("decoded repo has zero always-sent hub field: %+v", rp)
		}
	}
	if id.Username == "" {
		t.Fatal("whoami decoded no username")
	}
	// The hub derives the feed owner and the whoami username through the same
	// stable-key normalization, so a repo owned by the session user carries
	// the whoami username byte-for-byte. Dibs' own "your repos" match is
	// case-insensitive (pkg/api matches rp.Owner with strings.EqualFold), so
	// a divergence would still pair the repos here while breaking the byte
	// identity the hub guarantees. Entries owned by other users say nothing
	// about this session, so only the matching entries are pinned. On
	// anonymised fixtures both sides are the script's "user" placeholder, so
	// what this pins is that hack/record-hub-fixtures.sh rewrote them
	// consistently; the real-value form of the guarantee is enforced at
	// record time, where the real values still exist (the script aborts on a
	// case-diverging owner).
	for _, rp := range repos {
		if strings.EqualFold(rp.Owner, id.Username) && rp.Owner != id.Username {
			t.Errorf("repo %s owner %q differs from whoami username %q: the hub normalizes both through the same stable-key pass, so they must be byte-identical", rp.RepoID, rp.Owner, id.Username)
		}
	}
}
