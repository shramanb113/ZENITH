// Package filterform is the simple filter form of the SDKs and the HTTP API,
// {"tenant": "acme", "year": {"gte": 2020}}, turned into a zenith.Filter.
package filterform

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Error is a filter Parse cannot read, as opposed to one zenith refuses.
type Error string

func (e Error) Error() string { return string(e) }

func errorf(format string, args ...any) error { return Error(fmt.Sprintf(format, args...)) }

// equalsSpec matches a field with a value, or with any of a list of them.
func equalsSpec(field string, v any) map[string]any {
	if list, ok := v.([]any); ok {
		return map[string]any{"op": "in", "field": field, "values": list}
	}
	return map[string]any{"op": "eq", "field": field, "value": v}
}

// Parse turns {field: value} into a ZENITH filter: a plain value means
// equals, a list any of, {"gte", "lte"} a range, {"not": value or list} none of,
// {"exists": bool} has the field or not. All fields must match.
func Parse(filters map[string]any) (zenith.Filter, bool, error) {
	var zero zenith.Filter
	if len(filters) == 0 {
		return zero, false, nil
	}
	fields := make([]string, 0, len(filters))
	for f := range filters {
		fields = append(fields, f)
	}
	slices.Sort(fields)
	all := make([]any, 0, len(fields))
	for _, field := range fields {
		v, ok := filters[field].(map[string]any)
		if !ok {
			all = append(all, equalsSpec(field, filters[field]))
			continue
		}
		if len(v) == 0 {
			return zero, false, errorf("filter on %q: empty condition; use a value, a list, or {gte, lte, not, exists}", field)
		}
		rng := map[string]any{"op": "range", "field": field}
		for k, x := range v {
			switch k {
			case "gte":
				rng["min"] = x
			case "lte":
				rng["max"] = x
			case "not":
				all = append(all, map[string]any{"op": "not", "args": []any{equalsSpec(field, x)}})
			case "exists":
				want, ok := x.(bool)
				if !ok {
					return zero, false, errorf("filter on %q: exists takes true or false", field)
				}
				leaf := map[string]any{"op": "exists", "field": field}
				if !want {
					leaf = map[string]any{"op": "not", "args": []any{leaf}}
				}
				all = append(all, leaf)
			default:
				return zero, false, errorf("filter on %q: unknown operator %q; use a value, a list, or {gte, lte, not, exists}", field, k)
			}
		}
		_, gte := v["gte"]
		_, lte := v["lte"]
		if (gte || lte) && rng["min"] == nil && rng["max"] == nil {
			// A range with no bounds would match every number.
			return zero, false, errorf("filter on %q: gte and lte are empty; give a number", field)
		}
		if len(rng) > 2 {
			all = append(all, rng)
		}
	}
	spec, err := json.Marshal(map[string]any{"op": "and", "args": all})
	if err != nil {
		return zero, false, err
	}
	f, err := zenith.FilterFromJSON(spec)
	if err != nil {
		return zero, false, err
	}
	return f, true, nil
}
