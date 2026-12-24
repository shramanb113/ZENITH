package zenith

import "fmt"

// Location names where a passage of a file sits, from its attributes (a
// Citation's or a Result's): "a.go:40-62", "manual.pdf, page 12", or just the
// file when no position was recorded. It is "" for a document that was not
// added as a file, even one with its own "source" attribute.
func Location(attrs map[string]any) string {
	source := FileOf(attrs)
	if source == "" {
		return ""
	}
	if page := attrInt(attrs, "_page"); page > 0 {
		return fmt.Sprintf("%s, page %d", source, page)
	}
	if line, end := attrInt(attrs, "_line"), attrInt(attrs, "_line_end"); line > 0 && end >= line {
		return fmt.Sprintf("%s:%d-%d", source, line, end)
	}
	return source
}

// FileOf returns the file a passage was cut from, "" for a document that was
// not added as a file. "source" alone does not say so: callers use that name
// themselves.
func FileOf(attrs map[string]any) string {
	source, _ := attrs["source"].(string)
	for _, name := range []string{"_chunk", "_image", "_source"} {
		if _, ok := attrs[name]; ok {
			return source
		}
	}
	return ""
}

// attrInt reads a numeric attribute, 0 when absent.
func attrInt(attrs map[string]any, name string) int {
	switch v := attrs[name].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}
