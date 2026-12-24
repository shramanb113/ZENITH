package modelspec

import (
	"regexp"
	"testing"
)

func TestEveryRegistryFileIsPinned(t *testing.T) {
	var urls []string
	for _, m := range Models() {
		urls = append(urls, m.ModelURL, m.VocabURL, m.DenseURL)
	}
	for _, m := range RerankerModels() {
		urls = append(urls, m.ModelURL)
	}
	for _, m := range VisualModels() {
		urls = append(urls, m.VisionModelURL, m.TextModelURL, m.VocabURL, m.MergesURL)
	}
	revision := regexp.MustCompile(`/resolve/[0-9a-f]{40}/`)
	for _, u := range urls {
		if u != "" && (!revision.MatchString(u) || len(SHA256(u)) != 64) {
			t.Errorf("%s: needs a fixed revision and a checksum", u)
		}
	}
}
