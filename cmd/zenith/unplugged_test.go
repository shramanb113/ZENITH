package main

import (
	"context"
	"os"
	"runtime"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/activitylog"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// missingDrive returns a drive letter nothing is mounted on, which is what an
// unplugged drive looks like. Windows answers "path not found" for its files.
func missingDrive(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("needs a drive letter; the rule itself is tested in TestFilePresent_OnlyNotExistMeansGone")
	}
	for c := 'Z'; c >= 'D'; c-- {
		if _, err := os.Stat(string(c) + `:\`); os.IsNotExist(err) {
			return string(c) + ":"
		}
	}
	t.Skip("every drive letter is in use")
	return ""
}

// Nothing that runs on its own, or on request, may delete the documents of
// files on a drive that is merely not there.
func TestUnpluggedDrive_DeletesNothing(t *testing.T) {
	for name, run := range map[string]func(*testing.T, *zenith.DB, string){
		"prune": func(t *testing.T, db *zenith.DB, _ string) {
			res, err := pruneIndex(context.Background(), db, nil, false)
			if err != nil || res.RemovedDocs != 0 {
				t.Errorf("prune = %+v, %v", res, err)
			}
		},
		"sync at watch startup": func(t *testing.T, db *zenith.DB, docs string) {
			if n := syncStale(context.Background(), db, []string{docs}); n != 0 {
				t.Errorf("syncStale removed %d files", n)
			}
		},
		"index": func(t *testing.T, db *zenith.DB, docs string) {
			sum, err := indexDirectory(context.Background(), db, activitylog.Noop(), docs, nil, nil, nil)
			if err != nil || sum.Removed != 0 {
				t.Errorf("indexDirectory = %+v, %v", sum, err)
			}
		},
		"status": func(t *testing.T, db *zenith.DB, _ string) {
			if st := collectStatus(db); st.MissingFiles != 0 {
				t.Errorf("status reports %d files missing", st.MissingFiles)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			drive := missingDrive(t)
			withTestCLIFlags(t)
			db, _, teardown, err := buildDB()
			if err != nil {
				t.Fatal(err)
			}
			defer teardown()
			docs := drive + `\docs`
			id := docs + `\a.txt`
			if err := db.AddWithAttrs(context.Background(), id, "on the other drive", zenith.Attrs{"source": id}); err != nil {
				t.Fatal(err)
			}

			run(t, db, docs)

			if _, found, _ := db.Get(id); !found {
				t.Fatal("the document was deleted")
			}
		})
	}
}
