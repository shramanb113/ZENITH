package dataset

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LongFact is the planted-fact set of design/RELEVANCE_EXPERIMENTS.md ("Open
// limit"): one sentence about something else is put into a long document and
// asked for in other words.
type LongFact struct {
	Name  string
	Docs  map[string]string // long documents, by file name without extension
	Notes []string          // unrelated passage-length documents, see LoadLongFact
	Cases []LongCase
}

// LongCase is one planted fact and the question that asks for it.
type LongCase struct {
	ID       string `json:"_id"`
	Doc      string `json:"doc"`
	Position string `json:"position"` // start, middle or end
	Fact     string `json:"fact"`
	Query    string `json:"query"`
}

// Planted returns c's document with its fact added to the paragraph at c's
// position.
func (l *LongFact) Planted(c LongCase) string {
	p := strings.Split(l.Docs[c.Doc], "\n\n")
	i := len(p) - 1
	switch c.Position {
	case "start":
		i = 1 // the first paragraph after the title
	case "middle":
		i = len(p) / 2
	}
	p[i] += " " + c.Fact
	return strings.Join(p, "\n\n")
}

// LoadLongFact reads dir/questions.jsonl, the documents it names (<doc>.txt,
// paragraphs separated by blank lines) and dir/notes.txt, one document of a
// passage's length per line. The notes are there so that the index holds enough
// entries for the library to measure noise against the index itself, as it does
// for real collections of long documents. They are as long as passages because
// one-line notes set that noise far higher than prose does.
func LoadLongFact(dir string) (*LongFact, error) {
	l := &LongFact{Name: filepath.Base(dir), Docs: map[string]string{}}
	read := func(name string) (string, error) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")), err
	}
	err := lines(filepath.Join(dir, "questions.jsonl"), func(line string) error {
		var c LongCase
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			return err
		}
		if c.ID == "" || c.Fact == "" || c.Query == "" || (c.Position != "start" && c.Position != "middle" && c.Position != "end") {
			return fmt.Errorf("incomplete case %q", c.ID)
		}
		if _, ok := l.Docs[c.Doc]; !ok {
			text, err := read(c.Doc + ".txt")
			if err != nil {
				return err
			}
			if strings.Count(text, "\n\n") < 2 {
				return fmt.Errorf("%s: fewer than three paragraphs", c.Doc)
			}
			l.Docs[c.Doc] = text
		}
		l.Cases = append(l.Cases, c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	notes, err := read("notes.txt")
	if err != nil {
		return nil, err
	}
	for _, n := range strings.Split(notes, "\n") {
		if n = strings.TrimSpace(n); n != "" {
			l.Notes = append(l.Notes, n)
		}
	}
	if len(l.Cases) == 0 {
		return nil, fmt.Errorf("%s: no cases", dir)
	}
	return l, nil
}
