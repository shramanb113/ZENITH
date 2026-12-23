package zenith

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func citedIDs(t *testing.T, db *DB, query string, ro RetrieveOptions) []string {
	t.Helper()
	pc, err := db.Retrieve(context.Background(), query, ro)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range pc.Citations {
		ids = append(ids, c.ID)
	}
	slices.Sort(ids)
	return ids
}

func addAll(t *testing.T, db *DB, docs map[string]string) {
	t.Helper()
	for id, text := range docs {
		if err := db.Add(context.Background(), id, text); err != nil {
			t.Fatal(err)
		}
	}
}

func relevanceOf(t *testing.T, db *DB, query string) map[string]float64 {
	t.Helper()
	rs, err := db.Search(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	rel := map[string]float64{}
	for _, r := range rs {
		rel[r.ID] = r.Relevance
	}
	return rel
}

// By default a passage is kept when it is within 0.3 of the best candidate. A
// MinRelevance the caller sets, or a negative RelativeFloor, gives the absolute
// bar instead.
func TestRetrieve_DefaultMinRelevance(t *testing.T) {
	db := openRetrieveDB(t)
	addAll(t, db, map[string]string{
		"most": "kestrel harbour lantern orchard",
		"some": "kestrel harbour",
	})
	const query = "kestrel harbour lantern orchard velvet"
	rel := relevanceOf(t, db, query)
	if !(rel["most"] > 0.3 && rel["some"] < 0.3 && rel["some"] >= 0.3*rel["most"]) {
		t.Fatalf("fixture: want some within 0.3 of most but under 0.3, got %v", rel)
	}

	both, one := []string{"most", "some"}, []string{"most"}
	for _, c := range []struct {
		name string
		ro   RetrieveOptions
		want []string
	}{
		{"default", RetrieveOptions{}, both},
		{"the default spelled out", RetrieveOptions{RelativeFloor: 0.3, EmptyBelow: 0.05}, both},
		{"MinRelevance 0.3 is the old bar", RetrieveOptions{MinRelevance: 0.3}, one},
		{"negative RelativeFloor is the old bar", RetrieveOptions{RelativeFloor: -1}, one},
		{"negative MinRelevance keeps all", RetrieveOptions{MinRelevance: -1}, both},
	} {
		if got := citedIDs(t, db, query, c.ro); !slices.Equal(got, c.want) {
			t.Errorf("%s: cited %v, want %v", c.name, got, c.want)
		}
	}
}

// When even the best candidate is below 0.05 the default answer is nothing.
func TestRetrieve_DefaultEmptyBelow(t *testing.T) {
	db := openRetrieveDB(t)
	addAll(t, db, map[string]string{"stray": "the kestrel was seen"})
	query := "kestrel harbour lantern orchard velvet granite meadow copper saddle tundra " +
		"walnut beacon thistle marble cinder juniper pelican quartz bramble ferry"
	rel := relevanceOf(t, db, query)
	if !(rel["stray"] > 0 && rel["stray"] < 0.05) {
		t.Fatalf("fixture: want relevance in (0, 0.05), got %v", rel)
	}
	if got := citedIDs(t, db, query, RetrieveOptions{}); got != nil {
		t.Errorf("default cited %v, want nothing", got)
	}
	if got := citedIDs(t, db, query, RetrieveOptions{EmptyBelow: -1}); !slices.Equal(got, []string{"stray"}) {
		t.Errorf("negative EmptyBelow cited %v, want stray", got)
	}
}

func TestRetrieve_DefaultMaxPerSource(t *testing.T) {
	db := longDoc(t)
	addAll(t, db, map[string]string{"small": "tiny needle"})
	cited := func(maxPerSource int) map[string]int {
		pc, err := db.Retrieve(context.Background(), "needle", RetrieveOptions{
			MaxTokens: 100000, DuplicateThreshold: -1, MaxPerSource: maxPerSource})
		if err != nil {
			t.Fatal(err)
		}
		n := map[string]int{}
		for _, c := range pc.Citations {
			n[c.Source]++
		}
		return n
	}
	if got, want := cited(0), map[string]int{"doc": 1, "small": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("default cites %v, want %v", got, want)
	}
	if got := cited(-1); got["doc"] < 3 {
		t.Errorf("negative MaxPerSource cites %v, want several passages of doc", got)
	}
}

// The new defaults must not empty the answer to a clear keyword match, with or
// without an embedding model (Open without one in a no-CGo build), with a single
// candidate or several.
func TestRetrieve_DefaultsKeepClearKeywordMatch(t *testing.T) {
	for name, opts := range map[string][]Option{"keyword only": {WithBM25Only()}, "as built": nil} {
		t.Run(name, func(t *testing.T) {
			db, err := Open(":memory:", opts...)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			addAll(t, db, map[string]string{"refunds": "Refund window: items may be returned within thirty days."})
			for _, q := range []string{"refund", "refund window", "what is the refund window"} {
				if got := citedIDs(t, db, q, RetrieveOptions{}); !slices.Equal(got, []string{"refunds"}) {
					t.Errorf("one document, %q: cited %v", q, got)
				}
			}
			addAll(t, db, map[string]string{"other": "PostgreSQL is a relational database."})
			if got := citedIDs(t, db, "refund window", RetrieveOptions{}); !slices.Contains(got, "refunds") {
				t.Errorf("two documents: cited %v", got)
			}
		})
	}
}

// A candidate with no relevance at all (here a sound-alike only) was dropped
// before and still is; with both floors off the relative rule it is kept, and
// nothing divides by the zero best.
func TestRetrieve_ZeroRelevanceCandidate(t *testing.T) {
	db := openRetrieveDB(t)
	addAll(t, db, map[string]string{"sound": "Lee"})
	const query = "Liu"
	if got := citedIDs(t, db, query, RetrieveOptions{MinRelevance: -1}); !slices.Equal(got, []string{"sound"}) {
		t.Fatalf("fixture: %q should find the sound-alike, cited %v", query, strings.Join(got, ","))
	}
	if rel := relevanceOf(t, db, query); rel["sound"] != 0 {
		t.Fatalf("fixture: want relevance 0, got %v", rel)
	}
	if got := citedIDs(t, db, query, RetrieveOptions{}); got != nil {
		t.Errorf("default cited %v, want nothing", got)
	}
	if got := citedIDs(t, db, query, RetrieveOptions{EmptyBelow: -1}); !slices.Equal(got, []string{"sound"}) {
		t.Errorf("no EmptyBelow: cited %v, want sound", got)
	}
}
