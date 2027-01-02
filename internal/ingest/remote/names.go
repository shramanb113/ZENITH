package remote

// An object's name becomes a file path in the copy, and the tools differ in
// what they refuse. So the names are listed first, and one that would leave the
// copy's folder stops the fetch before anything is downloaded.

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

func listArgs(src source) []string {
	switch src.kind {
	case "s3":
		bucket, prefix, _ := strings.Cut(strings.TrimPrefix(src.url, "s3://"), "/")
		args := []string{"s3api", "list-objects-v2", "--bucket", bucket, "--query", "Contents[].Key", "--output", "json"}
		if prefix != "" {
			args = append(args, "--prefix", prefix+"/")
		}
		return args
	case "gs":
		return []string{"ls", "-r", src.url + "/**"}
	}
	return []string{"list", src.url}
}

// listedNames reads a listing into names relative to the address.
func listedNames(src source, out []byte) ([]string, error) {
	var names []string
	switch src.kind {
	case "s3":
		if len(strings.TrimSpace(string(out))) == 0 {
			return nil, nil
		}
		if err := json.Unmarshal(out, &names); err != nil {
			return nil, fmt.Errorf("reading the bucket listing: %w", err)
		}
		_, prefix, _ := strings.Cut(strings.TrimPrefix(src.url, "s3://"), "/")
		if prefix != "" {
			for i := range names {
				names[i] = strings.TrimPrefix(names[i], prefix+"/")
			}
		}
	case "gs":
		for _, line := range strings.Split(string(out), "\n") {
			if name, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), src.url+"/"); ok {
				names = append(names, name)
			}
		}
	default:
		for _, line := range strings.Split(string(out), "\n") {
			if i := strings.LastIndex(line, "; Content Length:"); i >= 0 {
				names = append(names, strings.TrimPrefix(line[:i], "INFO: "))
			}
		}
	}
	return names, nil
}

// leavesFolder reports whether a name could be written outside the folder it
// is copied into, on any system.
func leavesFolder(name string) bool {
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) {
		return true
	}
	for _, p := range strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' }) {
		// A drive letter, or "..", which Windows also reads with trailing
		// dots and spaces.
		if len(p) >= 2 && p[1] == ':' && (p[0]|0x20) >= 'a' && (p[0]|0x20) <= 'z' {
			return true
		}
		if strings.Contains(p, "..") && strings.Trim(p, ". ") == "" {
			return true
		}
	}
	return false
}

// checkNames lists the bucket and refuses a name that would leave the copy.
func checkNames(ctx context.Context, src source, cmd *exec.Cmd, t bucketTool) error {
	var errOut strings.Builder
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// gsutil fails on an empty folder; the copy then decides.
		if src.kind == "gs" && strings.Contains(errOut.String(), "matched no objects") {
			return nil
		}
		return toolError(t, src, append(out, errOut.String()...), err)
	}
	names, err := listedNames(src, out)
	if err != nil {
		return err
	}
	for _, name := range names {
		if leavesFolder(name) {
			return refuse("the bucket holds %q, which would be written outside the copy; nothing was downloaded", redactOutput(name, src.secret))
		}
	}
	return nil
}
