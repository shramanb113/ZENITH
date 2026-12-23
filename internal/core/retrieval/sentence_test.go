package retrieval

import (
	"slices"
	"strings"
	"testing"
)

func TestSentences(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("word ", 90))
	for _, c := range []struct {
		name string
		text string
		want []string
	}{
		{"empty", " \n\n ", nil},
		{
			"prose splits after . ! ? and on blank lines, not inside a number",
			"The first sentence has at least eight words in it. Is the second one, at 3.5 metres, long enough too? Yes, the third sentence is also long enough!\n\nA fourth one follows a blank line without any stop",
			[]string{
				"The first sentence has at least eight words in it.",
				"Is the second one, at 3.5 metres, long enough too?",
				"Yes, the third sentence is also long enough!",
				"A fourth one follows a blank line without any stop",
			},
		},
		{
			"a wrapped prose line is not a boundary",
			"This sentence was wrapped by the program that\nwrote the file and goes on to its end.",
			[]string{"This sentence was wrapped by the program that\nwrote the file and goes on to its end."},
		},
		{
			"a markdown list splits between items",
			"- the first item of the list has eight whole words\n- the second item of the list has eight words\n- the third item of the list has eight words",
			[]string{
				"- the first item of the list has eight whole words",
				"- the second item of the list has eight words",
				"- the third item of the list has eight words",
			},
		},
		{
			"Go code splits on line ends",
			"func Add(a int, b int, c int, d int) (sum int) {\n\tsum = a + b + c + d // add all of the four numbers\n\treturn sum // and hand the total back to the caller\n}",
			[]string{
				"func Add(a int, b int, c int, d int) (sum int) {",
				"sum = a + b + c + d // add all of the four numbers",
				"return sum // and hand the total back to the caller\n}",
			},
		},
		{
			"a short piece joins the next, and a short last piece the one before",
			"Yes. The answer to that question is given in full here. No.",
			[]string{"Yes. The answer to that question is given in full here. No."},
		},
		{"a long piece is cut into parts of at most maxWords", long, []string{
			strings.TrimSpace(strings.Repeat("word ", 30)),
			strings.TrimSpace(strings.Repeat("word ", 30)),
			strings.TrimSpace(strings.Repeat("word ", 30)),
		}},
	} {
		got := Sentences(c.text, 40)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// Whatever the input, no piece is empty or over the limit, every piece is a
// slice of the text, and nothing is lost.
func TestSentences_PiecesCoverTheText(t *testing.T) {
	text := "A.\n\n  b!  c? " + strings.Repeat("long ", 101) + "end.\n \nx;\n\ty {\n}\n- z"
	got := Sentences(text, 25)
	rest := text
	var words []string
	for _, s := range got {
		if s == "" || len(strings.Fields(s)) > 25 {
			t.Fatalf("bad piece %q", s)
		}
		i := strings.Index(rest, s)
		if i < 0 {
			t.Fatalf("%q is not a slice of the text, in order", s)
		}
		rest = rest[i+len(s):]
		words = append(words, strings.Fields(s)...)
	}
	if !slices.Equal(words, strings.Fields(text)) {
		t.Fatalf("words lost or repeated: %q", words)
	}
}

func TestPassageAround_CentresOnTheSentence(t *testing.T) {
	filler := strings.Repeat("lorem ipsum dolor sit amet ", 40)
	sentence := "The night coach leaves from stand F."
	text := filler + sentence + " " + filler
	got := PassageAround(text, sentence, 30)
	at := strings.Index(got, sentence)
	if at < 0 || len(strings.Fields(got)) != 30 {
		t.Fatalf("got %d words: %q", len(strings.Fields(got)), got)
	}
	before := len(strings.Fields(got[:at]))
	after := len(strings.Fields(got[at+len(sentence):]))
	if before < 10 || after < 10 {
		t.Fatalf("sentence not centred: %d words before, %d after", before, after)
	}
	if got := PassageAround(text, sentence, 3); got != "The night coach" {
		t.Errorf("a window shorter than the sentence starts at it, got %q", got)
	}
	end := PassageAround(filler+sentence, sentence, 20)
	if !strings.HasSuffix(end, sentence) || len(strings.Fields(end)) != 20 {
		t.Errorf("a sentence at the end keeps a full window, got %q", end)
	}
	if got := PassageAround("short text", "text", 30); got != "short text" {
		t.Errorf("short text changed: %q", got)
	}
	if got := PassageAround(text, "not in the text", 30); got != "" {
		t.Errorf("unknown sentence should give nothing, got %q", got)
	}
}

func TestBestPassage_KeepsLineBreaksAndIndentation(t *testing.T) {
	filler := strings.Repeat("x := 1\n", 60)
	code := "func refundWindow() int {\n\t// days\n\treturn 14\n}"
	got := BestPassage(filler+code+"\n"+filler, "refundWindow days return", 20)
	if !strings.Contains(got, code) {
		t.Fatalf("code was reflowed: %q", got)
	}
}

func TestBestPassage_StopWordsAreNotQueryWords(t *testing.T) {
	text := strings.Repeat("what are the rules and how is that for them ", 20) +
		"Sourdough needs feeding. " + strings.Repeat("plain filler words here ", 40)
	got := BestPassage(text, "what is the sourdough", 20)
	if !strings.Contains(got, "Sourdough") {
		t.Fatalf("stop words outweighed the one content word: %q", got)
	}
}

func TestBestPassage_NoMatchIsTheOpeningNotTheMiddle(t *testing.T) {
	text := "Opening words of the text. " + strings.Repeat("filler and more of it ", 40) + "Closing words."
	if got := BestPassage(text, "zebra", 12); !strings.HasPrefix(got, "Opening words") {
		t.Fatalf("got %q", got)
	}
}
