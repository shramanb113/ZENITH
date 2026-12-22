package zenith_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// factDoc is a long document with one fact planted part of the way through.
type factDoc struct {
	id       string
	at       float64 // where the fact goes, as a share of the text
	fact     string
	query    string // asks for the fact in other words
	subjects []string
	actions  []string
	objects  []string
}

var factDocs = []factDoc{
	{
		id: "harbour", at: 0.02,
		fact:     "The emergency diesel generator behind the customs shed is refuelled on the first Monday of each month.",
		query:    "how often does the backup power unit at the port get fuel",
		subjects: []string{"The harbour pilot", "A crane operator", "The tide clerk", "Each tug captain", "The berth planner", "A customs officer", "The dock foreman"},
		actions:  []string{"records", "checks", "reviews", "reports", "schedules", "inspects", "confirms"},
		objects:  []string{"the arrival of bulk carriers", "the depth of the eastern channel", "the stacking of empty containers", "the mooring lines on quay four", "the manifest of refrigerated cargo", "the queue of lorries at the gate", "the condition of the fenders", "the pilot ladder rota", "the ballast declarations"},
	},
	{
		id: "orchard", at: 0.50,
		fact:     "Frost alarms in the pear orchard ring when the air drops below one degree above freezing.",
		query:    "what temperature triggers the cold warning for the pear trees",
		subjects: []string{"The head grower", "A seasonal picker", "The irrigation hand", "Each apprentice", "The packing supervisor", "A visiting agronomist", "The beekeeper"},
		actions:  []string{"notes", "measures", "discusses", "plans", "records", "samples", "tends"},
		objects:  []string{"the pruning of the old apple rows", "the sugar content of early plums", "the drip lines on the south slope", "the thinning of young fruit", "the grafting of heritage stock", "the crates waiting for the cider press", "the windbreak of poplars", "the compost behind the barn", "the hives along the hedge"},
	},
	{
		id: "museum", at: 0.98,
		fact:     "The curator keeps the spare key to the textile vault inside the blue cabinet on the third floor.",
		query:    "where can I find the backup key for the fabric storeroom",
		subjects: []string{"The registrar", "A volunteer guide", "The conservator", "Each night warden", "The exhibitions officer", "A visiting scholar", "The archivist"},
		actions:  []string{"catalogues", "photographs", "describes", "labels", "surveys", "rehouses", "logs"},
		objects:  []string{"the bronze coins from the river dig", "the loan agreement for the portrait", "the humidity of the map room", "the lighting over the ceramic cases", "the letters of the founding family", "the school visit timetable", "the frames awaiting repair", "the clock collection", "the donation ledger"},
	},
}

// text is about 3000 tokens of sentences that differ from one another, with the
// fact at d.at.
func (d factDoc) text() string {
	const sentences = 170
	when := []string{"before the morning meeting", "after the weekly review", "during the autumn season", "whenever the weather turns", "at the end of each shift", "as part of the yearly audit", "while the office is quiet", "ahead of the public holiday", "once the paperwork is signed", "in the slow weeks of winter", "when a colleague asks for it"}
	why := []string{"so that nothing is missed", "because the insurers require it", "to keep the budget honest", "for the benefit of newcomers", "since last year's mistake", "to avoid a second visit", "in case the board asks"}
	planted := int(d.at * sentences)
	var b strings.Builder
	for i := 0; i < sentences; i++ {
		if i == planted {
			b.WriteString(d.fact + " ")
		}
		fmt.Fprintf(&b, "%s %s %s %s, %s. ",
			d.subjects[i%len(d.subjects)], d.actions[(i/2)%len(d.actions)], d.objects[(i*5+i/7)%len(d.objects)],
			when[(i*3+i/11)%len(when)], why[(i*2+i/5)%len(why)])
		if i%6 == 5 {
			b.WriteString("\n\n")
		}
	}
	return b.String()
}

// A long document asked about one of its facts is ranked first, wherever in the
// text the fact sits and however the document was added. Relevance is logged
// and not required: one sentence in a long passage can score low (see
// design/RELEVANCE_EXPERIMENTS.md).
func TestLongDocRanksFirstWherever(t *testing.T) {
	ctx := context.Background()
	ways := map[string]func(*testing.T, *zenith.DB, factDoc){
		"Add": func(t *testing.T, db *zenith.DB, d factDoc) {
			if err := db.Add(ctx, d.id, d.text()); err != nil {
				t.Fatal(err)
			}
		},
		"AddFile": func(t *testing.T, db *zenith.DB, d factDoc) {
			p := filepath.Join(t.TempDir(), d.id+".txt")
			if err := os.WriteFile(p, []byte(d.text()), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := db.AddFile(ctx, p, zenith.FileID(d.id)); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, add := range ways {
		t.Run(name, func(t *testing.T) {
			db, err := zenith.Open(":memory:", zenith.WithRequireSemantic())
			if errors.Is(err, zenith.ErrSemanticUnavailable) {
				t.Skip("no embedding model in this build")
			}
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, d := range factDocs {
				add(t, db, d)
			}
			for _, d := range factDocs {
				rs, err := db.Search(ctx, d.query)
				if err != nil {
					t.Fatal(err)
				}
				if len(rs) == 0 {
					t.Errorf("%s (fact at %.0f%%): no results", d.id, d.at*100)
					continue
				}
				// A file's results are its passages, "<id>#c<n>".
				doc, _, _ := strings.Cut(rs[0].ID, "#")
				t.Logf("%s (fact at %.0f%%): first %s, relevance %.2f", d.id, d.at*100, rs[0].ID, rs[0].Relevance)
				if doc != d.id {
					t.Errorf("%s (fact at %.0f%%): first result %s, want this document", d.id, d.at*100, rs[0].ID)
				}
			}
		})
	}
}
