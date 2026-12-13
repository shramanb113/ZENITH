package retrieval

import (
	"strings"
	"testing"
)

func TestBestPassage_PicksTheWindowThatAnswersTheQuery(t *testing.T) {
	filler := strings.Repeat("lorem ipsum dolor sit amet ", 40) // 200 words
	text := filler + "The refund window for annual subscriptions is fourteen days. " + filler
	got := BestPassage(text, "refund window annual subscriptions", 30)
	if !strings.Contains(got, "fourteen days") {
		t.Fatalf("passage misses the answer: %q", got)
	}
	if n := len(strings.Fields(got)); n > 30 {
		t.Fatalf("passage has %d words, limit 30", n)
	}
}

func TestBestPassage_MatchesInflectedFormsAndIgnoresCase(t *testing.T) {
	text := strings.Repeat("filler words here ", 50) + "REFUNDS are issued within days. " + strings.Repeat("more filler ", 50)
	if got := BestPassage(text, "refund", 20); !strings.Contains(got, "REFUNDS") {
		t.Fatalf("got %q", got)
	}
}

func TestBestPassage_ShortTextAndNoMatchBehaveSensibly(t *testing.T) {
	if got := BestPassage("short text", "anything", 50); got != "short text" {
		t.Errorf("short text changed: %q", got)
	}
	long := strings.Repeat("alpha beta gamma ", 100)
	got := BestPassage(long, "zzz", 12)
	if !strings.HasPrefix(got, "alpha beta") || len(strings.Fields(got)) != 12 {
		t.Errorf("no-match fallback should be the opening window, got %q", got)
	}
	if got := BestPassage(long, "alpha", 0); got != strings.TrimSpace(long) {
		t.Error("words <= 0 must return the text unchanged")
	}
}

func TestAssemble_AnOversizedBestHitIsTruncatedNotDropped(t *testing.T) {
	hits := []Hit{{ID: "big", Text: strings.Repeat("word ", 500)}}
	c := Assemble(hits, Budget{MaxTokens: 50})
	if len(c.Citations) != 1 || c.Citations[0].ID != "big" {
		t.Fatalf("citations = %+v", c.Citations)
	}
	if c.Tokens > 50 || !c.Truncated {
		t.Fatalf("tokens=%d truncated=%v, want <=50 and truncated", c.Tokens, c.Truncated)
	}
}

func TestAssemble_SeparatorsCountAgainstTheBudget(t *testing.T) {
	hits := []Hit{{ID: "a", Text: strings.Repeat("x", 36)}, {ID: "b", Text: strings.Repeat("y", 36)}}
	c := Assemble(hits, Budget{MaxTokens: 20, Count: func(s string) int { return len(s) / 4 }})
	if got := len(c.Text) / 4; got > 20 {
		t.Fatalf("text is %d tokens by the same counter, over budget 20: %q", got, c.Text)
	}
}
