package evalrun

import (
	"flag"
	"io"
	"strings"
	"testing"
)

func TestKnobs_RelativeFloor(t *testing.T) {
	var k Knobs
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	BindKnobs(fs, &k)
	if err := fs.Parse(strings.Fields("-relative-floor 0.5 -empty-below 0.1")); err != nil {
		t.Fatal(err)
	}
	ro := k.retrieveOptions()
	if ro.RelativeFloor != 0.5 || ro.EmptyBelow != 0.1 {
		t.Errorf("retrieve options = %+v", ro)
	}
	rec := k.record(Options{}.Chunking)
	if rec["relative-floor"] != "0.5" || rec["empty-below"] != "0.1" {
		t.Errorf("recorded = %v", rec)
	}
	search := []config{{name: "hybrid"}}
	retrieve := []config{{name: "retrieve", retrieve: true}}
	for name, k := range map[string]Knobs{"-relative-floor": {RelativeFloor: 0.5}, "-empty-below": {RelativeFloor: 0.5, EmptyBelow: 0.1}} {
		if err := k.check(search); err == nil {
			t.Errorf("%s without a config that reads it was accepted", name)
		}
		if err := k.check(retrieve); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The library reads EmptyBelow only with the relative floor, which ships on.
	if err := (Knobs{EmptyBelow: 0.1}).check(retrieve); err != nil {
		t.Errorf("-empty-below alone: err = %v", err)
	}
	for name, k := range map[string]Knobs{"floor off": {RelativeFloor: -1, EmptyBelow: 0.1}, "-min-relevance": {MinRelevance: 0.3, EmptyBelow: 0.1}} {
		if err := k.check(retrieve); err == nil || !strings.Contains(err.Error(), "-empty-below") {
			t.Errorf("-empty-below with %s: err = %v", name, err)
		}
	}
}
