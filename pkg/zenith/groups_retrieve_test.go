package zenith

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	groupQuery = "how warm should my pets tank be"
	groupFact  = "The aquarium heater stays at twenty-five degrees for the angelfish."
)

var groupTopic = topicEmbedder{topic: map[string]bool{"warm": true, "tank": true, "pets": true,
	"aquarium": true, "heater": true, "angelfish": true, "degrees": true}}

// seedBuriedFact stores one long passage holding the fact among sentences on
// other things, and more short passages that are slightly on topic as a whole
// than Retrieve considers candidates.
func seedBuriedFact(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	filler := strings.Repeat("The committee met on Tuesday and agreed the minutes of the last meeting without changes. ", 6)
	docs := map[string]string{"buried": filler + groupFact + " " + filler}
	for i := range 40 {
		docs[fmt.Sprintf("near-%02d", i)] = fmt.Sprintf("Entry %d says the warm room was booked again for the spring fair.", i)
	}
	if err := db.AddBatch(ctx, docs); err != nil {
		t.Fatal(err)
	}
}

func retrievesFact(t *testing.T, db *DB) bool {
	t.Helper()
	pc, err := db.Retrieve(context.Background(), groupQuery, RetrieveOptions{MinRelevance: -1})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(pc.Text, "aquarium heater")
}

func openTopic(t *testing.T, path string, opts ...Option) *DB {
	t.Helper()
	db, err := Open(path, append([]Option{WithEmbedder(groupTopic), WithoutWordVectors()}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestRetrieve_SentenceVectorsFindABuriedFact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	db := openTopic(t, path)
	seedBuriedFact(t, db)
	if !retrievesFact(t, db) {
		t.Fatal("the fact was not retrieved from the delta")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openTopic(t, path)
	if !retrievesFact(t, db) {
		t.Fatal("the fact was not retrieved after reopening")
	}
	db.Close()

	// Turned off, the stored vectors are ignored.
	if retrievesFact(t, openTopic(t, path, WithoutSentenceVectors())) {
		t.Fatal("the fact was retrieved without sentence vectors, so the test shows nothing")
	}
}

// Search ranks by passage vectors only, whatever is stored, and shares no cache
// entry with Retrieve.
func TestSearch_UnchangedBySentenceVectors(t *testing.T) {
	ctx := context.Background()
	with, without := openTopic(t, ":memory:"), openTopic(t, ":memory:", WithoutSentenceVectors())
	seedBuriedFact(t, with)
	seedBuriedFact(t, without)
	for _, q := range []string{groupQuery, "committee minutes", "warm"} {
		want, err := without.Search(ctx, q, Limit(100))
		if err != nil {
			t.Fatal(err)
		}
		check := func(when string) {
			t.Helper()
			got, err := with.Search(ctx, q, Limit(100))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%q %s: Search differs with sentence vectors stored", q, when)
			}
		}
		check("first")
		if _, err := with.Retrieve(ctx, q, RetrieveOptions{MinRelevance: -1}); err != nil {
			t.Fatal(err)
		}
		check("after Retrieve")
	}
	// The other order: Retrieve after Search has cached the query.
	if !retrievesFact(t, with) {
		t.Error("Retrieve was answered from Search's cache")
	}
}
