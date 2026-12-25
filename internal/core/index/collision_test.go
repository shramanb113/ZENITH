package index

import (
	"context"
	"hash/fnv"
	"testing"
)

// Ids are stored under a 64-bit hash. A second id with the same hash must not
// read or delete the first one's document.
func TestHashCollisionDoesNotReachTheOtherDocument(t *testing.T) {
	ctx := context.Background()
	e := newTestEngine()
	defer e.Close()
	if err := e.AddDoc(ctx, BatchDoc{ID: "a", Text: "hello world"}); err != nil {
		t.Fatal(err)
	}
	// Stand in for a collision: file "a"'s document under "b"'s hash.
	h := fnv.New64a()
	h.Write([]byte("b"))
	other := fnv.New64a()
	other.Write([]byte("a"))
	e.idMapping[h.Sum64()] = "a"
	e.docText[h.Sum64()] = "hello world"
	if text, ok := e.GetText("b"); ok {
		t.Errorf("GetText(b) = %q", text)
	}
	if err := e.Remove(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.idMapping[h.Sum64()]; !ok {
		t.Error("Remove(b) deleted the document of another id")
	}
	if _, ok := e.GetText("a"); !ok {
		t.Error("document a is gone")
	}
}
