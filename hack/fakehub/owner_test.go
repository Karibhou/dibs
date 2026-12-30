package main

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/hivecommons/dibs/pkg/auth"
	"github.com/hivecommons/dibs/pkg/registry"
)

// The hub promises that a feed owner is byte-identical to the username whoami
// reports for the same user; Dibs' "your repos" matching depends on it. The
// recording is made as a user who owns a hive (stored on the hub under the
// prefixed identity "github:dev"), so if the two endpoints stop normalising
// alike, a re-record leaves no matching owner.
func TestFixtures_SessionUserOwnsARepo(t *testing.T) {
	read := func(name string, v any) {
		t.Helper()
		raw, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	var repos []registry.RepoProfile
	var id auth.Identity
	read("dibs-repos.json", &repos)
	read("whoami.json", &id)

	for _, rp := range repos {
		if rp.Owner == id.Username {
			return
		}
	}
	t.Errorf("no feed entry has owner %q, the recorded whoami username", id.Username)
}
