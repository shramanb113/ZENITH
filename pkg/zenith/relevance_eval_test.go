package zenith_test

import (
	"context"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Measures what Relevance is for: for every (query, document) pair, does
// "Relevance >= 0.5" agree with whether the document answers the query?
// Queries include typos, sound-alikes, paraphrases that share no words, topic
// neighbours that must NOT match, and questions the corpus cannot answer.
// Needs the bundled model; skipped without CGo.
func TestRelevance_AgreesWithHumanJudgementOnALabelledSet(t *testing.T) {
	db, err := zenith.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !db.Semantic() {
		t.Skip("needs the bundled embedding model")
	}
	ctx := context.Background()
	corpus := map[string]string{
		"k8s":      "Kubernetes orchestrates containers across a cluster of machines. Operators extend it so stateful software can manage itself.",
		"pg":       "PostgreSQL is a relational database with strong transaction guarantees. Point-in-time recovery lets you rewind before a bad deploy.",
		"car":      "The automobile engine needs fresh oil every few thousand miles. A worn belt or low coolant is why a motor overheats on long trips.",
		"refund":   "Refund policy: customers may return items within thirty days for a full refund to the original payment method.",
		"smith":    "Contact Smith in accounting about the quarterly invoice. Smith approves every purchase order above five thousand dollars.",
		"onboard":  "New hires get a laptop on day one and access to the wiki by lunch. The buddy programme pairs everyone with a teammate.",
		"garden":   "Tomatoes and basil grow well in a sunny vegetable garden when watered every morning.",
		"travel":   "Book flights at least six weeks ahead. Hotel reimbursements require the original receipt.",
		"security": "Passwords must be rotated every ninety days and stored in the company password manager, never in a spreadsheet.",
		"mongo":    "MongoDB stores documents as flexible JSON and scales horizontally with sharding.",
		"bike":     "Check tyre pressure before every ride and lubricate the chain monthly to keep a bicycle running smoothly.",
		"health":   "Employees receive twenty days of paid leave and full medical coverage after the probation period.",
	}
	if err := db.AddBatch(ctx, corpus); err != nil {
		t.Fatal(err)
	}
	type q struct {
		text string
		want []string // documents that answer it; empty = unanswerable
	}
	qs := []q{
		{"kubernetes cluster", []string{"k8s"}}, {"kubernetse clustr", []string{"k8s"}}, {"container orchestration", []string{"k8s"}},
		{"postgresql transactions", []string{"pg"}}, {"how do I rewind a database after a bad deploy", []string{"pg"}},
		{"how do I look after my vehicle", []string{"car"}}, {"why does my motor overheat", []string{"car"}},
		{"what is the refund window", []string{"refund"}}, {"can I get my money back", []string{"refund"}},
		{"Smyth invoice", []string{"smith"}}, {"who approves purchase orders", []string{"smith"}},
		{"what happens in the first week for a new employee", []string{"onboard"}},
		{"growing vegetables", []string{"garden"}}, {"when should I book a flight", []string{"travel"}},
		{"how often do I change my password", []string{"security"}}, {"json document database", []string{"mongo"}},
		{"how do I service my bicycle", []string{"bike"}}, {"vacation days and insurance", []string{"health"}},
		{"quantum chromodynamics lecture", nil}, {"best pizza recipe", nil}, {"history of the roman empire", nil},
		{"zebra migration patterns", nil}, {"how to knit a sweater", nil},
	}
	correct, total := 0, 0
	var misses []string
	for _, c := range qs {
		rs, err := db.Search(ctx, c.text, zenith.Limit(len(corpus)))
		if err != nil {
			t.Fatal(err)
		}
		isWant := map[string]bool{}
		for _, w := range c.want {
			isWant[w] = true
		}
		seen := map[string]bool{}
		for _, r := range rs {
			seen[r.ID] = true
			say := r.Relevance >= 0.5
			total++
			if say == isWant[r.ID] {
				correct++
			} else {
				misses = append(misses, c.text+" -> "+r.ID)
			}
		}
		for _, w := range c.want { // a wanted doc that was not even returned is a miss
			if !seen[w] {
				total++
				misses = append(misses, c.text+" -> "+w+" (not returned)")
			}
		}
	}
	acc := float64(correct) / float64(total)
	t.Logf("relevance accuracy %.4f (%d/%d); misses: %v", acc, correct, total, misses)
	if acc < 0.98 {
		t.Errorf("accuracy %.4f is below the 0.98 bar; misses: %v", acc, misses)
	}
}

// A second labelled set in different domains, written after the thresholds
// were fixed and never used to tune them: a check that the calibration holds
// on text it was not fitted to.
func TestRelevance_HoldsOnAnUntunedSetFromOtherDomains(t *testing.T) {
	db, err := zenith.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !db.Semantic() {
		t.Skip("needs the bundled embedding model")
	}
	ctx := context.Background()
	corpus := map[string]string{
		"lease":    "The tenant must pay rent on the first of each month and give sixty days written notice before vacating the apartment.",
		"nda":      "Both parties agree to keep confidential information secret for five years after the agreement ends.",
		"pasta":    "Boil the spaghetti for nine minutes, then toss it with garlic, olive oil and chilli flakes.",
		"bread":    "Knead the dough for ten minutes and let it rise in a warm place until it doubles in size.",
		"flu":      "Rest, drink plenty of fluids and take paracetamol to reduce a fever caused by influenza.",
		"sprain":   "Apply ice and compression to a sprained ankle and keep the foot elevated for two days.",
		"python":   "In Python a list comprehension builds a new list from an iterable in a single readable expression.",
		"git":      "Use git rebase to replay your commits on top of the latest main branch before opening a pull request.",
		"mars":     "The rover landed in a crater on Mars and began collecting soil samples for analysis.",
		"volcano":  "Magma rising through the crust can trigger earthquakes before a volcano erupts.",
		"marathon": "Increase your weekly mileage slowly and taper in the final two weeks before the marathon.",
		"budget":   "Track every expense for a month, then cap discretionary spending at thirty percent of income.",
	}
	if err := db.AddBatch(ctx, corpus); err != nil {
		t.Fatal(err)
	}
	type q struct {
		text string
		want []string
	}
	qs := []q{
		{"how much notice before I move out", []string{"lease"}}, {"when is rent due", []string{"lease"}},
		{"how long must the secrecy last", []string{"nda"}}, {"cooking spagetti", []string{"pasta"}},
		{"why is my dough not rising", []string{"bread"}}, {"what helps a high temperature", []string{"flu"}},
		{"twisted my ankle", []string{"sprain"}}, {"squash a list into one line", []string{"python"}},
		{"update my branch before a PR", []string{"git"}}, {"probe landed on the red planet", []string{"mars"}},
		{"earthquakes before an eruption", []string{"volcano"}}, {"training plan for a 26 mile race", []string{"marathon"}},
		{"how do I save money each month", []string{"budget"}},
		{"who won the football match", nil}, {"translate this sentence into french", nil},
		{"stock price of an airline", nil}, {"how tall is mount everest", nil},
	}
	correct, total := 0, 0
	var misses []string
	for _, c := range qs {
		rs, err := db.Search(ctx, c.text, zenith.Limit(len(corpus)))
		if err != nil {
			t.Fatal(err)
		}
		isWant := map[string]bool{}
		for _, w := range c.want {
			isWant[w] = true
		}
		seen := map[string]bool{}
		for _, r := range rs {
			seen[r.ID] = true
			total++
			if (r.Relevance >= 0.5) == isWant[r.ID] {
				correct++
			} else {
				misses = append(misses, c.text+" -> "+r.ID)
			}
		}
		for _, w := range c.want {
			if !seen[w] {
				total++
				misses = append(misses, c.text+" -> "+w+" (not returned)")
			}
		}
	}
	acc := float64(correct) / float64(total)
	t.Logf("untuned-set relevance accuracy %.4f (%d/%d); misses: %v", acc, correct, total, misses)
	if acc < 0.95 {
		t.Errorf("accuracy %.4f on the untuned set; misses: %v", acc, misses)
	}
}
