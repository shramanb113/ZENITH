package remote

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestFetchHeld_OthersWaitUntilReleased(t *testing.T) {
	_, address := testRepo(t, map[string]string{"a.md": "text"})
	o := Options{Root: t.TempDir()}
	dir, release, err := FetchHeld(context.Background(), address, o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := Fetch(ctx, address, o); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a second fetch of a held copy: %v", err)
	}
	release()
	if got, err := Fetch(context.Background(), address, o); err != nil || got != dir {
		t.Fatalf("after release: %q, %v", got, err)
	}
}

func TestFetch_SSHAccountsDoNotShareACopy(t *testing.T) {
	folder := func(address string) string {
		t.Helper()
		src, err := parse(address)
		if err != nil {
			t.Fatalf("%s: %v", address, err)
		}
		return filepath.Join(src.segments...)
	}
	same := [][]string{
		{"git@host:owner/repo", "ssh://git@host/owner/repo", "https://host/owner/repo", "git@host:/owner/repo"},
		{"alice@host:/srv/project", "ssh://alice@host/srv/project"},
	}
	for _, group := range same {
		for _, a := range group[1:] {
			if folder(a) != folder(group[0]) {
				t.Errorf("%s and %s got different folders", a, group[0])
			}
		}
	}
	apart := []string{"alice@host:project", "bob@host:project", "alice@host:/project", "https://host/project"}
	seen := map[string]string{}
	for _, a := range apart {
		if other, ok := seen[folder(a)]; ok {
			t.Errorf("%s and %s share %s", a, other, folder(a))
		}
		seen[folder(a)] = a
	}
}
