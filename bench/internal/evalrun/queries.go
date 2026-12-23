package evalrun

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// ReadQueryIDs reads one query id per line; blank lines and lines starting
// with # are skipped. A file that lists none is an error, not "every query".
func ReadQueryIDs(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, line := range strings.Split(string(b), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			ids = append(ids, line)
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("%s: no query ids", path)
	}
	return ids, nil
}

// selectQueries narrows the judged queries to the listed ones, if any, then to
// the first limit. recorded is what the report keeps: nil when no list
// narrowed them.
func selectQueries(judged, listed []string, limit int) (ids, recorded []string, err error) {
	ids = judged
	if len(listed) > 0 {
		for _, id := range listed {
			if !slices.Contains(judged, id) {
				return nil, nil, fmt.Errorf("query %q is not a judged query of this split", id)
			}
		}
		ids = slices.Clone(listed)
		slices.Sort(ids)
		ids = slices.Compact(ids)
	}
	if limit > 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	if len(listed) > 0 {
		recorded = ids
	}
	return ids, recorded, nil
}
