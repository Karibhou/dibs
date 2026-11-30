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
