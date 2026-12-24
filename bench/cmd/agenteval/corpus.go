package main

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// corpusExts are the text files the arms see. Every arm sees the same set, so
// these are all extensions ZENITH indexes.
var corpusExts = map[string]bool{
	".go": true, ".md": true, ".py": true, ".js": true, ".ts": true,
	".yml": true, ".yaml": true, ".txt": true,
}

// inCorpus leaves out hidden paths, test data and labels, and this harness.
func inCorpus(name string) bool {
	if !corpusExts[strings.ToLower(path.Ext(name))] {
		return false
	}
	if strings.HasPrefix(name, "bench/cmd/agenteval/") || strings.HasPrefix(name, "bench/labels/") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") || part == "testdata" || part == "vendor" || part == "node_modules" {
			return false
		}
	}
	return true
}

// exportCorpus writes the text files of repo at commit under root and returns
// their slash-separated names, sorted.
func exportCorpus(repo, commit, root string) ([]string, error) {
	cmd := exec.Command("git", "-C", repo, "-c", "core.autocrlf=false", "archive", "--format=tar", commit, ":/")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git archive %s: %v: %s", commit, err, stderr.String())
	}
	var names []string
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || !inCorpus(h.Name) || !filepath.IsLocal(filepath.FromSlash(h.Name)) {
			continue
		}
		to := filepath.Join(root, filepath.FromSlash(h.Name))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return nil, err
		}
		content, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(to, content, 0o644); err != nil {
			return nil, err
		}
		names = append(names, h.Name)
	}
	slices.Sort(names)
	return names, nil
}
