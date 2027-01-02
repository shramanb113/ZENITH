package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The test binary stands in for aws, gsutil and azcopy: it records its
// arguments and mirrors FAKE_SOURCE into the destination it is given.
func TestMain(m *testing.M) {
	if source := os.Getenv("FAKE_SOURCE"); source != "" {
		os.Exit(fakeTool(source))
	}
	os.Exit(m.Run())
}

func fakeTool(source string) int {
	args := os.Args[1:]
	// FAKE_FAIL=copy lets the listing through and fails the copy.
	if f := os.Getenv("FAKE_FAIL"); (f == "" || f == "copy") && (slices.Contains(args, "list-objects-v2") || args[0] == "ls" || args[0] == "list") {
		return fakeList(source, args)
	}
	_ = os.WriteFile(os.Getenv("FAKE_ARGS"), []byte(strings.Join(args, "\n")), 0o600)
	var dest, from string
	for _, a := range args {
		if filepath.IsAbs(a) {
			dest = a
		}
		if strings.Contains(a, "://") {
			from = a
		}
	}
	if os.Getenv("FAKE_FAIL") != "" {
		os.Stderr.WriteString("denied for " + from + " key AKIAABCDEFGHIJKLMNOP")
		return 1
	}
	if slices.Contains(args, "--delete") || slices.Contains(args, "-d") || slices.Contains(args, "--delete-destination=true") {
		entries, _ := os.ReadDir(dest)
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(dest, e.Name()))
		}
	}
	err := filepath.WalkDir(source, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(source, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dest, rel), b, 0o600)
	})
	if err != nil {
		return 1
	}
	return 0
}

// fakeList prints source's files, and FAKE_NAME if set, as each tool does.
func fakeList(source string, args []string) int {
	entries, _ := os.ReadDir(source)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if n := os.Getenv("FAKE_NAME"); n != "" {
		names = append(names, n)
	}
	last := args[len(args)-1]
	switch {
	case slices.Contains(args, "list-objects-v2"):
		if i := slices.Index(args, "--prefix"); i >= 0 {
			for j := range names {
				names[j] = args[i+1] + names[j]
			}
		}
		_ = json.NewEncoder(os.Stdout).Encode(names)
	case args[0] == "ls":
		for _, n := range names {
			os.Stdout.WriteString(strings.TrimSuffix(last, "**") + n + "\n")
		}
	default:
		for _, n := range names {
			os.Stdout.WriteString("INFO: " + n + "; Content Length: 1.00 B\n")
		}
	}
	return 0
}

// fakeOnPath makes PATH hold only the stand-in tool, under name.
func fakeOnPath(t *testing.T, name string) (source, argsFile string) {
	t.Helper()
	bin := t.TempDir()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(filepath.Join(bin, name), os.O_CREATE|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	source, argsFile = t.TempDir(), filepath.Join(t.TempDir(), "args")
	t.Setenv("PATH", bin)
	t.Setenv("FAKE_SOURCE", source)
	t.Setenv("FAKE_ARGS", argsFile)
	return source, argsFile
}

func TestFetch_Buckets(t *testing.T) {
	for _, c := range []struct{ tool, address, deletes string }{
		{"aws", "s3://my-bucket/docs", "--delete"},
		{"gsutil", "gs://my-bucket/docs/", "-d"},
		{"azcopy", "https://acct.blob.core.windows.net/box/docs?sv=1&sig=s3cretTOKEN", "--delete-destination=true"},
	} {
		t.Run(c.tool, func(t *testing.T) {
			source, argsFile := fakeOnPath(t, c.tool)
			if err := os.WriteFile(filepath.Join(source, "a.md"), []byte("a"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(source, "b.md"), []byte("b"), 0o600); err != nil {
				t.Fatal(err)
			}
			o := Options{Root: t.TempDir()}
			dir, err := Fetch(context.Background(), c.address, o)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(dir, "s3cretTOKEN") || !strings.HasPrefix(dir, o.Root) {
				t.Errorf("copy kept in %s", dir)
			}
			args, _ := os.ReadFile(argsFile)
			if !slices.Contains(strings.Split(string(args), "\n"), c.deletes) {
				t.Errorf("%s was run without %s: %q", c.tool, c.deletes, args)
			}
			if err := os.Remove(filepath.Join(source, "b.md")); err != nil {
				t.Fatal(err)
			}
			if _, err := Fetch(context.Background(), c.address, o); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, "a.md")); err != nil {
				t.Error(err)
			}
			if _, err := os.Stat(filepath.Join(dir, "b.md")); err == nil {
				t.Error("a file removed from the bucket is still there")
			}

			t.Setenv("FAKE_FAIL", "1")
			_, err = Fetch(context.Background(), c.address, o)
			if err == nil {
				t.Fatal("a failing tool gave no error")
			}
			if msg := err.Error(); strings.Contains(msg, "s3cretTOKEN") || strings.Contains(msg, "AKIAABCDEFGHIJKLMNOP") || !strings.Contains(msg, "To fix") {
				t.Errorf("error: %s", msg)
			}
		})
	}
	if got := Redact("https://acct.blob.core.windows.net/box?sig=s3cretTOKEN"); strings.Contains(got, "s3cretTOKEN") {
		t.Errorf("Redact kept the token: %s", got)
	}
}

func TestFetch_NameThatLeavesTheFolder(t *testing.T) {
	for _, c := range []struct{ tool, address string }{
		{"aws", "s3://my-bucket/docs"},
		{"gsutil", "gs://my-bucket"},
		{"azcopy", "https://acct.blob.core.windows.net/box"},
	} {
		for _, name := range []string{"../../evil.md", `a\..\..\evil.md`, "a/.. /evil.md", "/etc/evil", "C:/evil.md"} {
			t.Run(c.tool+" "+name, func(t *testing.T) {
				source, argsFile := fakeOnPath(t, c.tool)
				_ = os.WriteFile(filepath.Join(source, "a.md"), []byte("a"), 0o600)
				t.Setenv("FAKE_NAME", name)
				o := Options{Root: t.TempDir()}
				if _, err := Fetch(context.Background(), c.address, o); !errors.Is(err, ErrAddress) {
					t.Fatalf("error: %v", err)
				}
				if _, err := os.Stat(argsFile); err == nil {
					t.Error("the copy was still run")
				}
			})
		}
	}
	for _, name := range []string{"a..b.md", "..hidden/x", "notes...md", "2024-01-01T10:00.log", "dir/"} {
		if leavesFolder(name) {
			t.Errorf("%q refused", name)
		}
	}
}

func TestFetch_MissingTool(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for address, tool := range map[string]string{"s3://b/x": "aws", "gs://b": "gsutil", "https://acct.blob.core.windows.net/box": "azcopy"} {
		_, err := Fetch(context.Background(), address, Options{Root: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), tool+" was not found: install") {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func TestParse_BadBuckets(t *testing.T) {
	for _, address := range []string{
		"s3://", "s3://bucket/../x", "s3://bucket/-x", "s3://-b/x", "s3://bucket/a&calc", "s3://bucket/a b",
		"s3://bucket/x?y=1", "s3://user@bucket/x", "gs://bucket//x",
		"https://acct.blob.core.windows.net", "https://acct.blob.core.windows.net/box?sig=a&x=\"|",
	} {
		if src, err := parse(address); err == nil {
			t.Errorf("%s accepted as %v", address, src.segments)
		}
	}
}

func TestFetch_RefIsForGitOnly(t *testing.T) {
	if _, err := Fetch(context.Background(), "s3://b", Options{Root: t.TempDir(), Ref: "main"}); err == nil {
		t.Error("a ref was accepted for a bucket")
	}
}
