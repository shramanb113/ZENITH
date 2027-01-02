package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestListArgs(t *testing.T) {
	for address, want := range map[string]string{
		"s3://b":          "s3api list-objects-v2 --bucket b --query Contents[].Key --output json",
		"s3://b/one/two/": "s3api list-objects-v2 --bucket b --query Contents[].Key --output json --prefix one/two/",
		"gs://b/one":      "ls -r gs://b/one/**",
		"https://acct.blob.core.windows.net/box?sig=x": "list https://acct.blob.core.windows.net/box?sig=x",
	} {
		src, err := parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(listArgs(src), " "); got != want {
			t.Errorf("%s: %s, want %s", address, got, want)
		}
	}
}

func TestListedNames(t *testing.T) {
	for _, c := range []struct {
		address, out string
		want         []string
	}{
		{"s3://b/p", `["p/a.md","p//etc/x"]`, []string{"a.md", "/etc/x"}},
		{"s3://b/p", "null\n", nil},
		{"s3://b", "", nil},
		{"gs://b/p", "gs://b/p/a.md\r\ngs://b/p/../x\r\n\nTOTAL: 2\n", []string{"a.md", "../x"}},
		{"https://acct.blob.core.windows.net/box", "INFO: a; b.md; Content Length: 1 B\n../x; Content Length: 2 B\nfooter\n", []string{"a; b.md", "../x"}},
	} {
		src, err := parse(c.address)
		if err != nil {
			t.Fatal(err)
		}
		got, err := listedNames(src, []byte(c.out))
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s %q: %q %v, want %q", c.address, c.out, got, err, c.want)
		}
	}
	src, _ := parse("s3://b")
	if _, err := listedNames(src, []byte("not a listing")); err == nil {
		t.Error("an unreadable listing was accepted")
	}
}

// A copy that fails after the listing leaves no new folder behind, and keeps
// one that was already there.
func TestFetch_CopyFailsAfterTheListing(t *testing.T) {
	for _, c := range []struct{ tool, address string }{
		{"aws", "s3://my-bucket"},
		{"gsutil", "gs://my-bucket"},
		{"azcopy", "https://acct.blob.core.windows.net/box?sig=s3cretTOKEN"},
	} {
		t.Run(c.tool, func(t *testing.T) {
			source, _ := fakeOnPath(t, c.tool)
			if err := os.WriteFile(filepath.Join(source, "a.md"), []byte("a"), 0o600); err != nil {
				t.Fatal(err)
			}
			o := Options{Root: t.TempDir()}
			t.Setenv("FAKE_FAIL", "copy")
			dir, err := Fetch(context.Background(), c.address, o)
			if err == nil || !strings.Contains(err.Error(), "To fix") || strings.Contains(err.Error(), "s3cretTOKEN") {
				t.Fatalf("error: %v", err)
			}
			if _, err := os.Stat(dir); err == nil {
				t.Error("a failed first fetch left its folder")
			}
			t.Setenv("FAKE_FAIL", "")
			if dir, err = Fetch(context.Background(), c.address, o); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FAKE_FAIL", "copy")
			if _, err := Fetch(context.Background(), c.address, o); err == nil {
				t.Fatal("no error")
			}
			if _, err := os.Stat(filepath.Join(dir, "a.md")); err != nil {
				t.Error("the earlier copy is gone")
			}
		})
	}
}

func TestFetch_EmptyBucketAndCancel(t *testing.T) {
	for _, c := range []struct{ tool, address string }{
		{"aws", "s3://my-bucket/docs"},
		{"gsutil", "gs://my-bucket"},
	} {
		fakeOnPath(t, c.tool)
		if _, err := Fetch(context.Background(), c.address, Options{Root: t.TempDir()}); err != nil {
			t.Errorf("%s: an empty bucket: %v", c.tool, err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := Fetch(ctx, c.address, Options{Root: t.TempDir()}); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: cancelled: %v", c.tool, err)
		}
	}
}

func TestFetch_BatchFileNeverGetsShellCharacters(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("batch files are a Windows matter")
	}
	bin := t.TempDir()
	marker := filepath.Join(bin, "ran")
	if err := os.WriteFile(filepath.Join(bin, "azcopy.cmd"), []byte("@echo ran> \""+marker+"\"\r\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	_, err := Fetch(context.Background(), "https://acct.blob.core.windows.net/box?sv=1&sig=x", Options{Root: t.TempDir()})
	if !errors.Is(err, ErrAddress) {
		t.Fatalf("error: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the batch file was run")
	}
}
