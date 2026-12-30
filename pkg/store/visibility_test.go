package store

import (
	"reflect"
	"testing"
)

func visibilityFixture() *Idea {
	return &Idea{Offers: []Offer{
		{RepoID: "org/pending-mine", Status: OfferPending},
		{RepoID: "org/pending-other", Status: OfferPending},
		{RepoID: "org/accepted-other", Status: OfferAccepted},
		{RepoID: "org/declined-mine", Status: OfferDeclined},
	}}
}

func ownsOnly(repos ...string) func(string) bool {
	return func(repoID string) bool {
		for _, r := range repos {
			if r == repoID {
				return true
			}
		}
		return false
	}
}

func TestHasStandingOfferTo(t *testing.T) {
	idea := visibilityFixture()
	cases := []struct {
		name  string
		owned []string
		want  bool
	}{
		{"pending offer to owned repo reveals", []string{"org/pending-mine"}, true},
		{"accepted offer to owned repo reveals", []string{"org/accepted-other"}, true},
		{"declined offer to owned repo does not reveal", []string{"org/declined-mine"}, false},
		{"no owned repo does not reveal", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := idea.HasStandingOfferTo(ownsOnly(tc.owned...)); got != tc.want {
				t.Fatalf("HasStandingOfferTo(%v) = %v, want %v", tc.owned, got, tc.want)
			}
		})
	}
}

func TestOffersVisibleTo(t *testing.T) {
	idea := visibilityFixture()

	got := idea.OffersVisibleTo(ownsOnly("org/pending-mine"))
	want := []Offer{idea.Offers[0], idea.Offers[2], idea.Offers[3]}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("owner of org/pending-mine sees %+v, want %+v", got, want)
	}

	got = idea.OffersVisibleTo(ownsOnly())
	want = []Offer{idea.Offers[2], idea.Offers[3]}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("viewer owning nothing sees %+v, want decided offers only %+v", got, want)
	}

	if got := (&Idea{Offers: []Offer{{RepoID: "x", Status: OfferPending}}}).OffersVisibleTo(ownsOnly()); got != nil {
		t.Fatalf("nothing visible: got %+v, want nil", got)
	}
}

func TestReadableBy(t *testing.T) {
	const (
		approved = ModerationApproved
		public   = VisibilityPublic
		private  = VisibilityPrivate
	)
	offerOwner := ownsOnly("org/pending-mine")
	cases := []struct {
		name       string
		visibility string
		moderation string
		viewer     string
		admin      bool
		owns       func(string) bool
		want       bool
	}{
		{"public approved, anonymous", public, approved, "", false, ownsOnly(), true},
		{"public approved, stranger", public, approved, "carol", false, ownsOnly(), true},
		{"private, anonymous", private, approved, "", false, offerOwner, false},
		{"private, stranger", private, approved, "carol", false, ownsOnly(), false},
		{"private, author casefold", private, approved, "ALICE", false, ownsOnly(), true},
		{"private, admin", private, approved, "root", true, ownsOnly(), true},
		{"private, standing offer owner", private, approved, "bob", false, offerOwner, true},
		{"private, declined offer owner", private, approved, "bob", false, ownsOnly("org/declined-mine"), false},
	}
	for _, state := range []string{ModerationPending, ModerationFlagged, ModerationRejected} {
		for _, vis := range []string{public, private} {
			for _, v := range []struct {
				viewer string
				admin  bool
				want   bool
			}{{"", false, false}, {"bob", false, false}, {"alice", false, true}, {"root", true, true}} {
				cases = append(cases, struct {
					name       string
					visibility string
					moderation string
					viewer     string
					admin      bool
					owns       func(string) bool
					want       bool
				}{state + " " + vis + ", viewer " + v.viewer, vis, state, v.viewer, v.admin, offerOwner, v.want})
			}
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idea := visibilityFixture()
			idea.Author, idea.Visibility, idea.ModerationState = "alice", tc.visibility, tc.moderation
			if got := idea.ReadableBy(tc.viewer, tc.admin, tc.owns); got != tc.want {
				t.Fatalf("ReadableBy(%q, admin=%v) = %v, want %v", tc.viewer, tc.admin, got, tc.want)
			}
		})
	}
}
