package main

import (
	"context"
	"testing"
)

// An id that no file system would accept as a name is still an id. Windows
// answers "invalid name" rather than "does not exist" for these.
func TestRm_IdsThatAreNotValidFileNames(t *testing.T) {
	withTestCLIFlags(t)
	ids := []string{"https://example.com/page?q=1", "notes*draft", "a|b", "<root>"}
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := db.Add(context.Background(), id, "some words"); err != nil {
			t.Fatal(err)
		}
	}
	teardown()

	if err := rmCmd.RunE(rmCmd, ids); err != nil {
		t.Fatalf("rm: %v", err)
	}

	db, _, teardown, err = buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	if left := db.IDs(""); len(left) != 0 {
		t.Fatalf("left in the index: %q", left)
	}
}
