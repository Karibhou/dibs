package mcpserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hivecommons/dibs/pkg/auth"
	"github.com/hivecommons/dibs/pkg/deps"
	"github.com/hivecommons/dibs/pkg/registry"
	"github.com/hivecommons/dibs/pkg/store"
)

// newViewerFixture builds a store, a registry with repos owned by Bob
// (mixed case) and dave, and MCP tools whose hub knows alice, bob, carol and
// dave bearer tokens.
func newViewerFixture(t *testing.T) (*store.Store, *tools) {
	t.Helper()
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	reg, err := registry.New(t.TempDir())
	if err != nil {
		t.Fatalf("registry.New: %v", err)
	}
	if err := reg.Merge([]registry.RepoProfile{
		{RepoID: "org/owned-by-bob", HiveID: "h1", Owner: "Bob", AcceptingIdeas: true},
		{RepoID: "org/owned-by-dave", HiveID: "h2", Owner: "dave", AcceptingIdeas: true},
	}); err != nil {
		t.Fatalf("registry.Merge: %v", err)
	}
	tls := &tools{cfg: Config{
		Hub: &auth.FakeHub{BearerTokens: map[string]auth.Identity{
			"alice-token": {Username: "alice"},
			"bob-token":   {Username: "bob"},
			"carol-token": {Username: "carol"},
			"dave-token":  {Username: "dave"},
		}},
		Deps: deps.Deps{Store: st, Registry: reg},
	}}
	return st, tls
}

// TestGetIdeaScopesMatchesAndPendingOffersToViewer pins the MCP get_idea
// tool to the same viewer rule as GET /api/ideas/{id}: only the author sees
// match state; pending offers surface only to the owner of the offered repo;
// decided offers are public record.
func TestGetIdeaScopesMatchesAndPendingOffersToViewer(t *testing.T) {
	st, tls := newViewerFixture(t)

	idea := &store.Idea{Author: "alice", AuthorDisplay: "Alice", Title: "Public", Body: "detail", Visibility: store.VisibilityPublic, Status: store.StatusOffered, ModerationState: store.ModerationApproved}
	if err := st.Create(idea); err != nil {
		t.Fatalf("Store.Create: %v", err)
	}
	decided := time.Now()
	// Store.Update preserves Offers from the existing record, so seed them
	// through Mutate, which is how the offer handlers write them.
	if _, err := st.Mutate(idea.ID, true, func(i *store.Idea) error {
		i.Matches = []store.Match{{RepoID: "org/owned-by-bob", Score: 0.9, Reason: "fit"}}
		i.Offers = []store.Offer{
			{RepoID: "org/owned-by-bob", Status: store.OfferPending, CreatedAt: decided},
			{RepoID: "org/owned-by-dave", Status: store.OfferPending, CreatedAt: decided},
			{RepoID: "org/declined", Status: store.OfferDeclined, CreatedAt: decided, DecidedAt: &decided},
		}
		return nil
	}); err != nil {
		t.Fatalf("Store.Mutate: %v", err)
	}

	cases := []struct {
		name        string
		token       string
		wantMatches int
		wantOffers  []string
	}{
		{name: "anonymous", token: "", wantMatches: 0, wantOffers: []string{"org/declined"}},
		{name: "non-owner", token: "carol-token", wantMatches: 0, wantOffers: []string{"org/declined"}},
		{name: "repo owner casefold", token: "bob-token", wantMatches: 0, wantOffers: []string{"org/owned-by-bob", "org/declined"}},
		{name: "author", token: "alice-token", wantMatches: 1, wantOffers: []string{"org/owned-by-bob", "org/owned-by-dave", "org/declined"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, out, err := tls.getIdea(context.Background(), callReq(tc.token), getIdeaInput{ID: idea.ID})
			if err != nil {
				t.Fatalf("getIdea: %v", err)
			}
			if len(out.Matches) != tc.wantMatches {
				t.Fatalf("matches = %+v, want %d", out.Matches, tc.wantMatches)
			}
			if len(out.Offers) != len(tc.wantOffers) {
				t.Fatalf("offers = %+v, want %v", out.Offers, tc.wantOffers)
			}
			for i, want := range tc.wantOffers {
				if out.Offers[i].RepoID != want {
					t.Fatalf("offers[%d] = %q, want %q (all: %+v)", i, out.Offers[i].RepoID, want, out.Offers)
				}
			}
		})
	}
}

// TestGetIdeaPrivateRevealedToStandingOfferOwner pins the MCP get_idea read
// gate to GET /api/ideas/{id}: a private idea is readable by its author and by
// the owner of a repo holding a pending or accepted offer, never by the owner
// of a declined offer or an unrelated user.
func TestGetIdeaPrivateRevealedToStandingOfferOwner(t *testing.T) {
	for name, status := range map[string]string{"pending": store.OfferPending, "accepted": store.OfferAccepted} {
		t.Run(name, func(t *testing.T) { testGetIdeaPrivateRevealedToStandingOfferOwner(t, status) })
	}
}

func testGetIdeaPrivateRevealedToStandingOfferOwner(t *testing.T, bobStatus string) {
	st, tls := newViewerFixture(t)

	idea := &store.Idea{Author: "alice", AuthorDisplay: "Alice", Title: "Secret", Body: "detail", Visibility: store.VisibilityPrivate, Status: store.StatusOffered, ModerationState: store.ModerationApproved}
	if err := st.Create(idea); err != nil {
		t.Fatalf("Store.Create: %v", err)
	}
	now := time.Now()
	if _, err := st.Mutate(idea.ID, true, func(i *store.Idea) error {
		i.Matches = []store.Match{{RepoID: "org/owned-by-bob", Score: 0.9, Reason: "fit"}}
		i.Offers = []store.Offer{
			{RepoID: "org/owned-by-bob", Status: bobStatus, CreatedAt: now},
			{RepoID: "org/owned-by-dave", Status: store.OfferDeclined, CreatedAt: now, DecidedAt: &now},
		}
		return nil
	}); err != nil {
		t.Fatalf("Store.Mutate: %v", err)
	}

	cases := []struct {
		name        string
		token       string
		wantFound   bool
		wantMatches int
		wantOffers  []string
	}{
		{name: "anonymous", token: ""},
		{name: "unrelated user", token: "carol-token"},
		{name: "declined offer owner", token: "dave-token", wantFound: false},
		{name: "standing offer owner casefold", token: "bob-token", wantFound: true, wantOffers: []string{"org/owned-by-bob", "org/owned-by-dave"}},
		{name: "author", token: "alice-token", wantFound: true, wantMatches: 1, wantOffers: []string{"org/owned-by-bob", "org/owned-by-dave"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, out, err := tls.getIdea(context.Background(), callReq(tc.token), getIdeaInput{ID: idea.ID})
			if !tc.wantFound {
				if !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("getIdea err = %v, want ErrNotFound", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("getIdea: %v", err)
			}
			if len(out.Matches) != tc.wantMatches {
				t.Fatalf("matches = %+v, want %d", out.Matches, tc.wantMatches)
			}
			if len(out.Offers) != len(tc.wantOffers) {
				t.Fatalf("offers = %+v, want %v", out.Offers, tc.wantOffers)
			}
			for i, want := range tc.wantOffers {
				if out.Offers[i].RepoID != want {
					t.Fatalf("offers[%d] = %q, want %q (all: %+v)", i, out.Offers[i].RepoID, want, out.Offers)
				}
			}
		})
	}
}

// TestGetIdeaPrivateReadableByAdmin pins get_idea to the HTTP rule for admins
// (TestAdminReadsPrivateIdeaButCannotWrite): a private idea is readable, but
// scoped like any non-author view.
func TestGetIdeaPrivateReadableByAdmin(t *testing.T) {
	st, tls := newViewerFixture(t)
	idea := &store.Idea{Author: "alice", AuthorDisplay: "Alice", Title: "Secret", Body: "detail", Visibility: store.VisibilityPrivate, Status: store.StatusOffered, ModerationState: store.ModerationApproved}
	if err := st.Create(idea); err != nil {
		t.Fatalf("Store.Create: %v", err)
	}
	if _, err := st.Mutate(idea.ID, true, func(i *store.Idea) error {
		i.Matches = []store.Match{{RepoID: "org/owned-by-bob", Score: 0.9, Reason: "fit"}}
		i.Offers = []store.Offer{{RepoID: "org/owned-by-bob", Status: store.OfferPending, CreatedAt: time.Now()}}
		return nil
	}); err != nil {
		t.Fatalf("Store.Mutate: %v", err)
	}

	get := func() (getIdeaOutput, error) {
		_, out, err := tls.getIdea(context.Background(), callReq("carol-token"), getIdeaInput{ID: idea.ID})
		return out, err
	}
	if _, err := get(); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("getIdea before carol is an admin: err = %v, want ErrNotFound", err)
	}
	t.Setenv("DIBS_ADMINS", "carol")
	out, err := get()
	if err != nil {
		t.Fatalf("getIdea as admin: %v", err)
	}
	if out.Description != "detail" || len(out.Matches) != 0 || len(out.Offers) != 0 {
		t.Fatalf("admin view = %+v, want the body without matches or pending offers", out)
	}
}
