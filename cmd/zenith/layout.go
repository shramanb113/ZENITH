package main

import (
	"fmt"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// layoutSample bounds the documents doctor and watch check for an old layout.
const layoutSample = 1000

// layoutChecks reports documents an earlier version stored differently, or
// without the sentence vectors they should have. An
// index that cannot be opened is left to indexChecks to explain.
func layoutChecks(path string, opts ...zenith.Option) []doctorCheck {
	db, err := zenith.Open(path, append(opts, zenith.WithReadOnly())...)
	if err != nil {
		return nil
	}
	defer db.Close()
	stale, checked := db.StaleLayout(layoutSample)
	if checked == 0 {
		return nil
	}
	if stale == 0 {
		return []doctorCheck{{name: "layout", ok: true, msg: fmt.Sprintf("%d documents checked, all in the current layout", checked)}}
	}
	return []doctorCheck{{name: "layout", warn: true,
		msg: fmt.Sprintf("%d of %d documents checked are stored in an older layout or lack sentence vectors", stale, checked),
		fix: "zenith index <directory>     (or add the documents again)"}}
}
