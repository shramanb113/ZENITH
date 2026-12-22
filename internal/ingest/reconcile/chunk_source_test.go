package reconcile

import "testing"

func TestSourceOf_PlainChunk(t *testing.T) {
	gone := func(string) bool { return false }
	for id, want := range map[string]string{
		"/x/a.md#c3": "/x/a.md", "/x/a.pdf#p2#c0": "/x/a.pdf", "/x/a.pdf#p2#img1": "/x/a.pdf",
		"/x/C#/a.md#c0": "/x/C#/a.md", "/x/guide.md#draft": "/x/guide.md#draft",
	} {
		if src, found := SourceOf(id, gone); found || src != want {
			t.Errorf("SourceOf(%q) = %q, %v; want %q", id, src, found, want)
		}
	}
}
