package remote

// Buckets are mirrored by the provider's own tool, with the login the user
// already gave it. Each address gets one folder of its own, so a mirror that
// deletes never reaches another copy.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	// What a bucket name and prefix may hold. Narrow on purpose: on Windows a
	// tool may be a batch file, which reads some characters as commands.
	bucketPath = regexp.MustCompile(`^[A-Za-z0-9._/=-]+$`)
	azureHost  = regexp.MustCompile(`^[a-z0-9]{3,24}\.blob\.core\.windows\.net$`)
	sasQuery   = regexp.MustCompile(`^[A-Za-z0-9._=&%:+/-]*$`)

	secretParam = regexp.MustCompile(`(?i)\b(sig|token|x-amz-signature|x-amz-security-token|x-goog-signature)(=|%3d)[^&\s"']+`)
	accessKey   = regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{16}\b`)
	// The user and token part of an address in a tool's output.
	userInfo = regexp.MustCompile(`://[^/\s'"@]+@`)
)

type bucketTool struct {
	name string
	hint string // what to do when it is missing or refuses
}

var bucketTools = map[string]bucketTool{
	"s3":    {"aws", "install the AWS CLI and sign in with `aws configure` or `aws sso login`"},
	"gs":    {"gsutil", "install the Google Cloud SDK and sign in with `gcloud auth login`"},
	"azure": {"azcopy", "install azcopy and sign in with `azcopy login`, or add a SAS token to the address"},
}

// parseBucket takes apart an s3://, gs:// or Azure blob address.
func parseBucket(u *url.URL) (source, error) {
	var src source
	var where string
	switch u.Scheme {
	case "s3", "gs":
		if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return src, refuse("a bucket address is %s://bucket/folder and nothing else; the tool signs in with your own login", u.Scheme)
		}
		src.kind = u.Scheme
		where = strings.TrimSuffix(u.Host+u.Path, "/")
		src.url = u.Scheme + "://" + where
	case "https":
		if u.User != nil || u.Fragment != "" || !sasQuery.MatchString(u.RawQuery) {
			return src, refuse("the Azure address is not valid")
		}
		src.kind = "azure"
		where = strings.TrimSuffix(u.Host+u.Path, "/")
		src.url = "https://" + where
		src.secret = u.RawQuery
		if src.secret != "" {
			src.url += "?" + src.secret
		}
		if strings.Trim(u.Path, "/") == "" {
			return src, refuse("name the container: https://account.blob.core.windows.net/container")
		}
	}
	if !bucketPath.MatchString(where) {
		return src, refuse("bucket and folder names may hold letters, digits and . _ - = only")
	}
	parts := strings.Split(where, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.HasPrefix(p, "-") {
			return src, refuse("the path cannot hold empty, . or .. parts, or parts starting with -")
		}
	}
	name := parts[0]
	if src.kind == "azure" {
		name, _, _ = strings.Cut(name, ".")
		name += "-" + parts[1]
	}
	src.segments = []string{"_" + src.kind, safeSegment(name) + "-" + hash(where)}
	return src, nil
}

// fetchBucket mirrors src into dir: what is gone from the bucket is deleted
// from dir.
func fetchBucket(ctx context.Context, src source, dir string) error {
	t := bucketTools[src.kind]
	var args []string
	switch src.kind {
	case "s3":
		args = []string{"s3", "sync", src.url, dir, "--delete", "--only-show-errors"}
	case "gs":
		args = []string{"-m", "-q", "rsync", "-r", "-d", "-e", src.url, dir}
	case "azure":
		args = []string{"sync", src.url, dir, "--recursive=true", "--delete-destination=true", "--log-level=NONE"}
	}
	path, err := exec.LookPath(t.name)
	if err != nil {
		return fmt.Errorf("%s was not found: %s", t.name, t.hint)
	}
	list := listArgs(src)
	if ext := strings.ToLower(filepath.Ext(path)); ext == ".bat" || ext == ".cmd" {
		for _, a := range append(list, args...) {
			if strings.ContainsAny(a, "&|<>^%!\"\r\n") {
				return refuse("%s is a batch file here, which cannot be given %q safely (a SAS token needs the .exe)", t.name, "&|<>^%!")
			}
		}
	}
	command := func(args []string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Env = append(os.Environ(), "AWS_PAGER=", "AWS_CLI_AUTO_PROMPT=off", "CLOUDSDK_CORE_DISABLE_PROMPTS=1")
		cmd.WaitDelay = 5 * time.Second
		return cmd
	}
	if err := checkNames(ctx, src, command(list), t); err != nil {
		return err
	}
	created, err := makeDir(dir)
	if err != nil {
		return err
	}
	out, err := run(command(args))
	if err == nil {
		return nil
	}
	if created {
		_ = os.RemoveAll(dir)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return toolError(t, src, out, err)
}

// toolError reports a failed run with its output, secrets removed.
func toolError(t bucketTool, src source, out []byte, err error) error {
	msg := redactOutput(string(out), src.secret)
	if msg == "" {
		msg = err.Error()
	}
	return fmt.Errorf("%s failed: %s\nTo fix: %s", t.name, msg, t.hint)
}

// redactOutput keeps the end of a tool's output with anything secret removed.
func redactOutput(out, secret string) string {
	if secret != "" {
		out = strings.ReplaceAll(out, secret, "REDACTED")
	}
	out = secretParam.ReplaceAllString(out, "$1$2REDACTED")
	out = accessKey.ReplaceAllString(out, "REDACTED")
	out = userInfo.ReplaceAllString(out, "://")
	out = strings.TrimSpace(out)
	if len(out) > 1500 {
		out = "…" + out[len(out)-1500:]
	}
	return out
}
