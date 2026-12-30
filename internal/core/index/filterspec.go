package index

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// A Filter is a predicate over a document's attributes, optionally with the
// structured description (Spec) it was built from. Search only needs the
// predicate; the spec lets the engine narrow the candidates with the attribute
// index instead of testing every document, and lets a filter travel over gRPC,
// HTTP and the command line.
type Filter struct {
	Pred Predicate
	Spec *FilterSpec
}

// FilterSpec is a serialisable filter expression:
//
//	{"op":"eq",     "field":"tenant", "value":"acme"}
//	{"op":"in",     "field":"lang",   "values":["en","hi"]}
//	{"op":"range",  "field":"year",   "min":2020, "max":2024}   (either bound optional)
//	{"op":"exists", "field":"tenant"}
//	{"op":"and",    "args":[ ... ]}   {"op":"or", "args":[ ... ]}
//	{"op":"not",    "args":[ { ... } ]}
//
// The meaning of each operator is that of the same-named function in package
// zenith (Eq, In, Range, Exists, And, Or, Not): values are strings, numbers
// (float64) or bools, a type mismatch never matches, a document without the
// field never matches a condition on it, and Not matches documents that lack it.
type FilterSpec struct {
	Op     string       `json:"op"`
	Field  string       `json:"field,omitempty"`
	Value  *SpecValue   `json:"value,omitempty"`
	Values []SpecValue  `json:"values,omitempty"`
	Min    *float64     `json:"min,omitempty"`
	Max    *float64     `json:"max,omitempty"`
	Args   []FilterSpec `json:"args,omitempty"`
}

// SpecValue is a typed attribute value in a spec: a JSON string, number or bool.
type SpecValue struct{ AttrValue }

func (v SpecValue) MarshalJSON() ([]byte, error) {
	switch v.Kind {
	case AttrString:
		return json.Marshal(v.S)
	case AttrBool:
		return json.Marshal(v.N != 0)
	case AttrNumber:
		return json.Marshal(v.N)
	}
	return nil, errors.New("filter: value has no type")
}

func (v *SpecValue) UnmarshalJSON(b []byte) error {
	var x any
	if err := json.Unmarshal(b, &x); err != nil {
		return err
	}
	switch t := x.(type) {
	case string:
		v.AttrValue = AttrValue{Kind: AttrString, S: t}
	case bool:
		n := 0.0
		if t {
			n = 1
		}
		v.AttrValue = AttrValue{Kind: AttrBool, N: n}
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return errors.New("filter: non-finite number")
		}
		v.AttrValue = AttrValue{Kind: AttrNumber, N: t}
	default:
		return fmt.Errorf("filter: value must be a string, number or bool, not %T", x)
	}
	return nil
}

// Limits keep a filter that arrives over the network from being an attack: a
// deeply nested or enormous expression is rejected before it is compiled.
const (
	MaxFilterDepth = 16
	MaxFilterNodes = 512
)

// ErrInvalidFilter is returned for a malformed filter expression.
var ErrInvalidFilter = errors.New("index: invalid filter")

// specKeys lists, for each operator, the keys it reads besides "op".
var specKeys = map[string][]string{
	"eq":       {"field", "value"},
	"in":       {"field", "values"},
	"range":    {"field", "min", "max"},
	"prefix":   {"field", "value"},
	"contains": {"field", "value"},
	"exists":   {"field"},
	"none":     {},
	"and":      {"args"},
	"or":       {"args"},
	"not":      {"args"},
}

// checkKeys refuses a key the node's operator does not read: ignoring it would
// widen the filter ({"op":"range","lte":100} would match every number). Keys are
// compared exactly, though encoding/json would also match another case. An
// unknown op, and anything past the limits, is left to Validate.
func checkKeys(data []byte, depth int, nodes *int) error {
	*nodes++
	if depth > MaxFilterDepth || *nodes > MaxFilterNodes {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidFilter, err)
	}
	rawOp, ok := obj["op"]
	if !ok {
		for k := range obj {
			if strings.EqualFold(k, "op") {
				return fmt.Errorf("%w: unknown key %q, write \"op\"", ErrInvalidFilter, k)
			}
		}
		return nil
	}
	var op string
	if err := json.Unmarshal(rawOp, &op); err != nil {
		return nil
	}
	allowed, known := specKeys[op]
	if !known {
		return nil
	}
	var unknown []string
	for k := range obj {
		if k != "op" && !slices.Contains(allowed, k) {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return fmt.Errorf("%w: unknown key %q in %q, which takes %s", ErrInvalidFilter,
			unknown[0], op, strings.Join(append([]string{"op"}, allowed...), ", "))
	}
	if raw, ok := obj["args"]; ok {
		var args []json.RawMessage
		if err := json.Unmarshal(raw, &args); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidFilter, err)
		}
		for _, a := range args {
			if err := checkKeys(a, depth+1, nodes); err != nil {
				return err
			}
		}
	}
	return nil
}

// ParseFilterSpec decodes and validates a JSON filter expression. A key the
// operator does not read is an error.
func ParseFilterSpec(data []byte) (*FilterSpec, error) {
	var s FilterSpec
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidFilter, err)
	}
	nodes := 0
	if err := checkKeys(data, 0, &nodes); err != nil {
		return nil, err
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// Validate checks structure and limits.
func (s *FilterSpec) Validate() error {
	nodes := 0
	return s.validate(0, &nodes)
}

func (s *FilterSpec) validate(depth int, nodes *int) error {
	*nodes++
	if depth > MaxFilterDepth {
		return fmt.Errorf("%w: nested deeper than %d", ErrInvalidFilter, MaxFilterDepth)
	}
	if *nodes > MaxFilterNodes {
		return fmt.Errorf("%w: more than %d nodes", ErrInvalidFilter, MaxFilterNodes)
	}
	needField := func() error {
		if s.Field == "" {
			return fmt.Errorf("%w: %q needs a field", ErrInvalidFilter, s.Op)
		}
		return nil
	}
	switch s.Op {
	case "eq":
		if err := needField(); err != nil {
			return err
		}
		if s.Value == nil || s.Value.Kind == 0 {
			return fmt.Errorf("%w: eq on %q needs a value", ErrInvalidFilter, s.Field)
		}
	case "in":
		if err := needField(); err != nil {
			return err
		}
		for _, v := range s.Values {
			if v.Kind == 0 {
				return fmt.Errorf("%w: in on %q has an untyped value", ErrInvalidFilter, s.Field)
			}
		}
	case "range":
		if err := needField(); err != nil {
			return err
		}
		if s.Min != nil && s.Max != nil && *s.Min > *s.Max {
			return fmt.Errorf("%w: range on %q has min > max", ErrInvalidFilter, s.Field)
		}
	case "exists":
		if err := needField(); err != nil {
			return err
		}
	case "prefix", "contains":
		if err := needField(); err != nil {
			return err
		}
		if s.Value == nil || s.Value.Kind != AttrString {
			return fmt.Errorf("%w: %s on %q needs a string value", ErrInvalidFilter, s.Op, s.Field)
		}
	case "none":
		// matches nothing (what a condition with an unusable value degrades to)
	case "and", "or":
		for i := range s.Args {
			if err := s.Args[i].validate(depth+1, nodes); err != nil {
				return err
			}
		}
	case "not":
		if len(s.Args) != 1 {
			return fmt.Errorf("%w: not takes exactly one argument", ErrInvalidFilter)
		}
		return s.Args[0].validate(depth+1, nodes)
	default:
		return fmt.Errorf("%w: unknown op %q", ErrInvalidFilter, s.Op)
	}
	return nil
}

// Compile turns a validated spec into a Filter (predicate plus the spec).
func (s *FilterSpec) Compile() (*Filter, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &Filter{Pred: s.predicate(), Spec: s}, nil
}

// anyMatch reports whether v satisfies cmp directly for a scalar value, or
// whether any of its elements satisfies cmp for an array value (never
// nested — see AttrValue.Arr). Every condition predicate below goes through
// this instead of testing v directly, so "eq"/"in"/"range"/"prefix"/
// "contains" all mean "any element matches" on an array-valued field for
// free, without a separate array-aware branch per operator.
func anyMatch(v AttrValue, cmp func(AttrValue) bool) bool {
	if v.Kind == AttrArray {
		for _, e := range v.Arr {
			if cmp(e) {
				return true
			}
		}
		return false
	}
	return cmp(v)
}

func (s *FilterSpec) predicate() Predicate {
	switch s.Op {
	case "eq":
		field, want := s.Field, keyOf(s.Value.AttrValue)
		cmp := func(e AttrValue) bool { return keyOf(e) == want }
		return func(a Attrs) bool { got, ok := a[field]; return ok && anyMatch(got, cmp) }
	case "in":
		field := s.Field
		set := make(map[attrKey]struct{}, len(s.Values))
		for _, v := range s.Values {
			set[keyOf(v.AttrValue)] = struct{}{}
		}
		cmp := func(e AttrValue) bool { _, in := set[keyOf(e)]; return in }
		return func(a Attrs) bool {
			got, ok := a[field]
			return ok && anyMatch(got, cmp)
		}
	case "range":
		field := s.Field
		lo, hi := math.Inf(-1), math.Inf(1)
		if s.Min != nil {
			lo = *s.Min
		}
		if s.Max != nil {
			hi = *s.Max
		}
		cmp := func(e AttrValue) bool { return e.Kind == AttrNumber && e.N >= lo && e.N <= hi }
		return func(a Attrs) bool {
			got, ok := a[field]
			return ok && anyMatch(got, cmp)
		}
	case "prefix":
		field, want := s.Field, s.Value.S
		cmp := func(e AttrValue) bool { return e.Kind == AttrString && strings.HasPrefix(e.S, want) }
		return func(a Attrs) bool {
			got, ok := a[field]
			return ok && anyMatch(got, cmp)
		}
	case "contains":
		field, want := s.Field, s.Value.S
		cmp := func(e AttrValue) bool { return e.Kind == AttrString && strings.Contains(e.S, want) }
		return func(a Attrs) bool {
			got, ok := a[field]
			return ok && anyMatch(got, cmp)
		}
	case "exists":
		field := s.Field
		return func(a Attrs) bool { _, ok := a[field]; return ok }
	case "none":
		return func(Attrs) bool { return false }
	case "and":
		ps := make([]Predicate, len(s.Args))
		for i := range s.Args {
			ps[i] = s.Args[i].predicate()
		}
		return func(a Attrs) bool {
			for _, p := range ps {
				if !p(a) {
					return false
				}
			}
			return true
		}
	case "or":
		ps := make([]Predicate, len(s.Args))
		for i := range s.Args {
			ps[i] = s.Args[i].predicate()
		}
		return func(a Attrs) bool {
			for _, p := range ps {
				if p(a) {
					return true
				}
			}
			return false
		}
	case "not":
		p := s.Args[0].predicate()
		return func(a Attrs) bool { return !p(a) }
	}
	return func(Attrs) bool { return false }
}

func (f *Filter) pred() Predicate {
	if f == nil {
		return nil
	}
	return f.Pred
}

func (f *Filter) spec() *FilterSpec {
	if f == nil {
		return nil
	}
	return f.Spec
}
