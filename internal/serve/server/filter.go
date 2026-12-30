package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/shramanb113/ZENITH/gen/go/zenithproto"
	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// attrsFromProto converts request metadata into engine attributes, rejecting
// what the engine cannot store (empty keys, non-finite numbers, untyped values).
func attrsFromProto(m map[string]*zenithproto.AttrValue) (index.Attrs, error) {
	if len(m) == 0 {
		return nil, nil
	}
	out := make(index.Attrs, len(m))
	for k, v := range m {
		if k == "" {
			return nil, errors.New("attribute keys must not be empty")
		}
		av, err := attrValueFromProto(v)
		if err != nil {
			return nil, fmt.Errorf("attribute %q: %w", k, err)
		}
		out[k] = av
	}
	return out, nil
}

func attrValueFromProto(v *zenithproto.AttrValue) (index.AttrValue, error) {
	switch x := v.GetKind().(type) {
	case *zenithproto.AttrValue_StringValue:
		return index.AttrValue{Kind: index.AttrString, S: x.StringValue}, nil
	case *zenithproto.AttrValue_BoolValue:
		n := 0.0
		if x.BoolValue {
			n = 1
		}
		return index.AttrValue{Kind: index.AttrBool, N: n}, nil
	case *zenithproto.AttrValue_NumberValue:
		if math.IsNaN(x.NumberValue) || math.IsInf(x.NumberValue, 0) {
			return index.AttrValue{}, errors.New("numbers must be finite")
		}
		return index.AttrValue{Kind: index.AttrNumber, N: x.NumberValue}, nil
	case *zenithproto.AttrValue_ArrayValue:
		vals := x.ArrayValue.GetValues()
		arr := make([]index.AttrValue, len(vals))
		for i, elem := range vals {
			av, err := attrValueFromProto(elem)
			if err != nil {
				return index.AttrValue{}, err
			}
			if av.Kind == index.AttrArray {
				return index.AttrValue{}, errors.New("nested arrays are not supported")
			}
			arr[i] = av
		}
		return index.AttrValue{Kind: index.AttrArray, Arr: arr}, nil
	}
	return index.AttrValue{}, errors.New("value must be a string, number, bool or array")
}

func attrsToProto(a zenith.Attrs) map[string]*zenithproto.AttrValue {
	if len(a) == 0 {
		return nil
	}
	out := make(map[string]*zenithproto.AttrValue, len(a))
	for k, v := range a {
		if pv := anyToProto(v); pv != nil {
			out[k] = pv
		}
	}
	return out
}

// anyToProto converts a value as the library returns it (string, float64,
// bool, or a slice of those) to its wire form.
func anyToProto(v any) *zenithproto.AttrValue {
	switch x := v.(type) {
	case string:
		return &zenithproto.AttrValue{Kind: &zenithproto.AttrValue_StringValue{StringValue: x}}
	case bool:
		return &zenithproto.AttrValue{Kind: &zenithproto.AttrValue_BoolValue{BoolValue: x}}
	case float64:
		return &zenithproto.AttrValue{Kind: &zenithproto.AttrValue_NumberValue{NumberValue: x}}
	case int:
		return &zenithproto.AttrValue{Kind: &zenithproto.AttrValue_NumberValue{NumberValue: float64(x)}}
	case []any:
		elems := make([]*zenithproto.AttrValue, 0, len(x))
		for _, e := range x {
			if pv := anyToProto(e); pv != nil {
				elems = append(elems, pv)
			}
		}
		return &zenithproto.AttrValue{Kind: &zenithproto.AttrValue_ArrayValue{ArrayValue: &zenithproto.AttrValueArray{Values: elems}}}
	}
	return nil
}

// filterFromProto converts a request's filter tree into an engine filter. The
// tree arrives from the network, so depth and size are bounded before anything
// is compiled.
func filterFromProto(n *zenithproto.FilterNode) (zenith.Filter, error) {
	nodes := 0
	spec, err := specFromProto(n, 0, &nodes)
	if err != nil {
		return zenith.Filter{}, err
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return zenith.Filter{}, err
	}
	return zenith.FilterFromJSON(raw)
}

func specFromProto(n *zenithproto.FilterNode, depth int, nodes *int) (*index.FilterSpec, error) {
	*nodes++
	if depth > index.MaxFilterDepth {
		return nil, fmt.Errorf("filter nested deeper than %d", index.MaxFilterDepth)
	}
	if *nodes > index.MaxFilterNodes {
		return nil, fmt.Errorf("filter has more than %d nodes", index.MaxFilterNodes)
	}
	group := func(op string, g *zenithproto.FilterGroup) (*index.FilterSpec, error) {
		s := &index.FilterSpec{Op: op}
		for _, c := range g.GetNodes() {
			cs, err := specFromProto(c, depth+1, nodes)
			if err != nil {
				return nil, err
			}
			s.Args = append(s.Args, *cs)
		}
		return s, nil
	}
	switch x := n.GetNode().(type) {
	case *zenithproto.FilterNode_And:
		return group("and", x.And)
	case *zenithproto.FilterNode_Or:
		return group("or", x.Or)
	case *zenithproto.FilterNode_Not:
		c, err := specFromProto(x.Not, depth+1, nodes)
		if err != nil {
			return nil, err
		}
		return &index.FilterSpec{Op: "not", Args: []index.FilterSpec{*c}}, nil
	case *zenithproto.FilterNode_Condition:
		c := x.Condition
		vals := make([]index.SpecValue, 0, len(c.GetValues()))
		for _, v := range c.GetValues() {
			av, err := attrValueFromProto(v)
			if err != nil {
				return nil, fmt.Errorf("filter on %q: %w", c.GetField(), err)
			}
			vals = append(vals, index.SpecValue{AttrValue: av})
		}
		// A field the operator does not read is refused, not dropped: a RANGE
		// with its bound in values would otherwise match every number.
		if op := c.GetOp(); op != zenithproto.FilterCondition_RANGE && (c.Min != nil || c.Max != nil) {
			return nil, fmt.Errorf("filter %s on %q does not take min or max", op, c.GetField())
		}
		if op := c.GetOp(); len(vals) > 0 && (op == zenithproto.FilterCondition_RANGE || op == zenithproto.FilterCondition_EXISTS) {
			return nil, fmt.Errorf("filter %s on %q does not take values", op, c.GetField())
		}
		s := &index.FilterSpec{Field: c.GetField()}
		switch c.GetOp() {
		case zenithproto.FilterCondition_EQ:
			if len(vals) != 1 {
				return nil, fmt.Errorf("filter EQ on %q needs exactly one value", c.GetField())
			}
			s.Op, s.Value = "eq", &vals[0]
		case zenithproto.FilterCondition_IN:
			s.Op, s.Values = "in", vals
		case zenithproto.FilterCondition_RANGE:
			s.Op = "range"
			if c.Min != nil {
				v := c.GetMin()
				s.Min = &v
			}
			if c.Max != nil {
				v := c.GetMax()
				s.Max = &v
			}
		case zenithproto.FilterCondition_EXISTS:
			s.Op = "exists"
		case zenithproto.FilterCondition_PREFIX:
			if len(vals) != 1 {
				return nil, fmt.Errorf("filter PREFIX on %q needs exactly one value", c.GetField())
			}
			s.Op, s.Value = "prefix", &vals[0]
		case zenithproto.FilterCondition_CONTAINS:
			if len(vals) != 1 {
				return nil, fmt.Errorf("filter CONTAINS on %q needs exactly one value", c.GetField())
			}
			s.Op, s.Value = "contains", &vals[0]
		default:
			return nil, fmt.Errorf("filter on %q has an unknown operator", c.GetField())
		}
		return s, nil
	}
	return nil, errors.New("filter node is empty")
}

// chunkFields describes where a search hit sits inside its source file, for
// ids of file chunks ("doc#p3#c1"). It returns nil for an ordinary document.
func chunkFields(id string, attrs zenith.Attrs) map[string]string {
	page, ok := attrs["_page"]
	if !ok {
		return nil
	}
	source := id
	if i := strings.LastIndex(id, "#p"); i >= 0 {
		source = id[:i]
	}
	f := map[string]string{"pdf_source": source, "page": fmt.Sprint(page)}
	switch {
	case attrs["_image"] != nil:
		f["chunk"], f["source_type"] = fmt.Sprint(attrs["_image"]), "ocr"
	default:
		f["chunk"], f["source_type"] = fmt.Sprint(attrs["_chunk"]), "text"
	}
	if bb, ok := attrs["_bbox"].(string); ok {
		f["bbox"] = bb
	}
	return f
}

// ChunkFieldsForTest exposes chunkFields to the external test package.
var ChunkFieldsForTest = chunkFields
