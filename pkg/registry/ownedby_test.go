package registry

import "testing"

func TestOwnedBy(t *testing.T) {
	reg, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := reg.Merge([]RepoProfile{
		{RepoID: "org/bobs", HiveID: "h1", Owner: "Bob"},
		{RepoID: "org/ownerless", HiveID: "h2"},
	}); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	for _, tc := range []struct {
		username, repoID string
		want             bool
	}{
		{"bob", "org/bobs", true},
		{"carol", "org/bobs", false},
		{"bob", "org/unregistered", false},
		{"", "org/ownerless", false},
	} {
		if got := OwnedBy(reg, tc.username)(tc.repoID); got != tc.want {
			t.Errorf("OwnedBy(%q)(%q) = %v, want %v", tc.username, tc.repoID, got, tc.want)
		}
	}
}
