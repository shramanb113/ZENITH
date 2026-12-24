package files

import "testing"

// Much project documentation is reStructuredText. It is plain text and a folder
// index must not leave it out.
func TestSupports_ReStructuredText(t *testing.T) {
	for _, ext := range []string{".rst", ".RST"} {
		if !Supports(ext) {
			t.Errorf("Supports(%q) = false, want true", ext)
		}
	}
}
