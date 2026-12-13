package retrieval

import (
	"strings"
	"testing"
)

func TestWindow_OverlapsAndCoversEveryWord(t *testing.T) {
	text := strings.Repeat("w ", 25) // 25 words
	spans := Window(text, 10, 3)
	// 0-10, 7-17, 14-24, 21-25
	want := [][2]int{{0, 10}, {7, 17}, {14, 24}, {21, 25}}
	if len(spans) != len(want) {
		t.Fatalf("got %d windows, want %d: %+v", len(spans), len(want), spans)
	}
	for i, w := range want {
		if spans[i].Start != w[0] || spans[i].End != w[1] {
			t.Errorf("window %d = [%d,%d), want [%d,%d)", i, spans[i].Start, spans[i].End, w[0], w[1])
		}
		if got := len(strings.Fields(spans[i].Text)); got != w[1]-w[0] {
			t.Errorf("window %d has %d words, want %d", i, got, w[1]-w[0])
		}
	}
}

func TestWindow_ExactFitIsOneWindowAndEmptyIsNone(t *testing.T) {
	if got := Window(strings.Repeat("w ", 10), 10, 3); len(got) != 1 {
		t.Errorf("exact fit gave %d windows, want 1", len(got))
	}
	if got := Window("   ", 10, 3); got != nil {
		t.Errorf("blank text gave %v, want nil", got)
	}
}

func TestWindow_BadSizesStillTerminate(t *testing.T) {
	if got := Window("a b c d e", 2, 2); len(got) == 0 {
		t.Error("overlap >= size must not loop forever or return nothing")
	}
}
