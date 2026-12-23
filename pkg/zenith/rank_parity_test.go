package zenith

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// Retrieve is what agents call, so it must rank as Search does. The corpus
// mixes passages that share a question's words with passages that only share
// its meaning, so that the two list weights give visibly different orders.
func TestRetrieveRanksLikeSearch(t *testing.T) {
	ctx := context.Background()
	db, err := Open(":memory:", WithRequireSemantic())
	if errors.Is(err, ErrSemanticUnavailable) {
		t.Skip("needs the embedding model (CGO build)")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	texts := []string{
		"How long a login stays valid is set by the session lifetime field.",
		"The session expired error code is listed in the appendix.",
		"Users are signed out automatically after thirty minutes of inactivity.",
		"A login form has a user name box and a password box.",
		"Stay calm and keep the meeting long enough to log every decision.",
		"Credentials become invalid once their time window closes.",
		"The long pier is a valid place to stay during the summer.",
		"We reuse open database connections instead of creating new ones.",
		"A connection is a relationship between two people.",
		"Pooling keeps a set of sockets ready for the next query.",
		"The swimming pool is closed for new connections of hoses.",
		"Opening a TCP link costs a handshake, so clients hold on to it.",
		"How to open a jar that is stuck.",
		"Every night a full copy of the data is written to another region.",
		"Restore the old chair by sanding the back and seat.",
		"If the disk dies, yesterday's snapshot brings the records back.",
		"Data recovery services advertise on the back of the magazine.",
		"Loss of weight can be recovered with a good diet.",
		"Requests above the quota are refused with status 429.",
		"Please slow down when driving past the school.",
		"A client that calls too often is throttled by the gateway.",
		"The limit of a function describes how fast it approaches a value.",
		"Too many cooks slow the kitchen down.",
		"Logs older than ninety days are deleted by the retention job.",
		"Old records can be found in the town archive.",
		"The lumberjack removed the old logs from the forest.",
		"Deploys roll out to one zone first and stop if errors rise.",
		"The rolling hills are a fine zone for a first walk.",
		"A bad release is reverted by pointing traffic at the previous build.",
		"Press releases are sent to traffic reporters each morning.",
	}
	docs := map[string]string{}
	for i, text := range texts {
		docs[string(rune('a'+i/26))+string(rune('a'+i%26))] = text
	}
	if err := db.AddBatch(ctx, docs); err != nil {
		t.Fatal(err)
	}

	queries := []string{
		"how long does a login stay valid",
		"how are open database connections reused",
		"how do we get data back after losing a disk",
		"what happens when a client sends too many requests",
		"how long are old logs kept",
		"how do we undo a bad release",
	}
	search := func(q string, opts ...SearchOption) []string {
		rs, err := db.Search(ctx, q, append(opts, Limit(30), WithoutRelevance())...)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, len(rs))
		for i, r := range rs {
			ids[i] = r.ID
		}
		return ids
	}
	weightsMatter := false
	for _, q := range queries {
		want := search(q)
		if !slices.Equal(want, search(q, WithWeights(2, 0, 0))) {
			weightsMatter = true
		}
		pc, err := db.Retrieve(ctx, q, RetrieveOptions{
			Diversity: 1, DuplicateThreshold: -1, MinRelevance: -1, PassageWords: -1,
			MaxTokens: 100000, Candidates: 30, SentenceTrim: -1, SentenceRank: -1,
		})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range pc.Citations {
			got = append(got, c.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q\nRetrieve %v\nSearch   %v", q, got, want)
		}
	}
	if !weightsMatter {
		t.Fatal("weight 2 and the default rank every query alike: this corpus cannot catch a difference")
	}
}
