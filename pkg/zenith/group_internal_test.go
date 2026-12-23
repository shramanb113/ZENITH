package zenith

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	"github.com/shramanb113/ZENITH/internal/core/index"
)

// documentGroup's cheap checks only skip work: it groups exactly what parsing
// every id would.
func TestDocumentGroup_GroupsWhatParsingWould(t *testing.T) {
	ids := []string{"", "a", "a#b", "guide#draft", "a#c1", "a#p2#c1", "a#p2#img1", "a#ocr#c1", "a#ocr3#c1", "a#c",
		"doc||c0", "doc|||c2", "doc||x", "doc||p3||c1", "doc||p3||c1||text||1,2,3,4", "a#c1||c0"}
	attrSets := []index.Attrs{nil, {"team": {}}, {"source": {}}, {"_page": {}}, {"_chunk": {}}}
	for _, files := range []bool{false, true} {
		group := documentGroup(files)
		for _, id := range ids {
			for _, attrs := range attrSets {
				wantDoc, want := "", false
				if doc, c := parseChunkID(id); c != nil {
					wantDoc, want = doc, true
				} else if files {
					ref, ok := chunkid.Parse(id)
					_, s := attrs["source"]
					_, p := attrs["_page"]
					_, n := attrs["_chunk"]
					if ok && (s || p || n) {
						wantDoc, want = "||"+ref.Doc, true // a file's key is apart from every document's
					}
				}
				if got, ok := group(id, attrs); got != wantDoc || ok != want {
					t.Errorf("files=%v %q %v: %q %v, want %q %v", files, id, attrs, got, ok, wantDoc, want)
				}
			}
		}
	}
}

// A file and a long document may share a name; they are still two things.
func TestSearch_GroupFilesKeepsSameNamedDocumentApart(t *testing.T) {
	ctx := context.Background()
	db := longDoc(t)
	if err := db.Add(ctx, "a.md", longText("needle", 100)); err != nil {
		t.Fatal(err)
	}
	path := writeFile(t, filepath.Join(t.TempDir(), "a.md"), "# Title\n\n"+longText("needle", 100))
	if n, err := db.AddFile(ctx, path, FileID("a.md")); err != nil || n < 3 {
		t.Fatalf("passages = %d, %v", n, err)
	}
	ids := resultIDs(t, db, "needle0 needle1", GroupFiles())
	if !slices.Contains(ids, "a.md") || filePassages(ids) != 1 {
		t.Errorf("want the document a.md and one passage of the file a.md, got %v", ids)
	}
}
