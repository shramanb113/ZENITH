// Package remote keeps a local copy of a source named by address (a git
// repository or a bucket), so that it can be indexed like any other folder. The copy is made by the user's own
// tools with their own login: ZENITH never asks for, reads or stores a key.
//
// Everything is written inside the copy's folder below Options.Root, and
// nothing that arrives there is ever run.
package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ErrAddress marks an address or ref that is not accepted.
var ErrAddress = errors.New("address not accepted")

// Options say where copies are kept and what to fetch.
type Options struct {
	// Root holds the copies. Empty means DefaultRoot().
	Root string
	// Ref is a git branch or tag; empty means the default branch.
	Ref string
}

// SharedLock takes a copy's folder for one user at a time, across processes,
// waiting until ctx ends. pkg/zenith sets it, with the lock it holds index
// files by; without it only callers in this process are held off.
var SharedLock func(ctx context.Context, dir string) (release func(), err error)

// DefaultRoot is ~/.zenith/sources.
func DefaultRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding the home folder: %w", err)
	}
	return filepath.Join(home, ".zenith", "sources"), nil
}

// source is an address taken apart.
type source struct {
	kind     string   // "git", "s3", "gs" or "azure"
	url      string   // what the tool is given
	protocol string   // git: the one transport it may use
	secret   string   // azure: the SAS token, never printed
	segments []string // the copy's folder below the root
}

// user@host:path, the short form of ssh. The "@" keeps it apart from a Windows
// drive letter.
var scpURL = regexp.MustCompile(`^([A-Za-z0-9._-]+)@([A-Za-z0-9._-]+):(.+)$`)

// IsURL reports whether arg is an address and not a folder. A folder that
// exists is always taken as the folder.
func IsURL(arg string) bool {
	if info, err := os.Stat(arg); err == nil && info.IsDir() {
		return false
	}
	return strings.Contains(arg, "://") || scpURL.MatchString(arg)
}

// Check reports whether arg is an address Fetch accepts. No error repeats arg:
// it may hold a password.
func Check(arg string) error {
	_, err := parse(arg)
	return err
}

// Redact returns arg without anything secret, for printing.
func Redact(arg string) string {
	u, err := url.Parse(arg)
	if err != nil || !strings.Contains(arg, "://") {
		return arg
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// Fetch brings the copy of arg up to date and returns its folder. Files that
// are gone at the source are gone from the folder too.
func Fetch(ctx context.Context, arg string, o Options) (string, error) {
	dir, release, err := FetchHeld(ctx, arg, o)
	if err == nil {
		release()
	}
	return dir, err
}

// FetchHeld is Fetch for a caller that goes on to read the copy: nothing else
// changes the folder until release is called. release is nil on an error.
func FetchHeld(ctx context.Context, arg string, o Options) (dir string, release func(), err error) {
	src, err := parse(arg)
	if err != nil {
		return "", nil, err
	}
	if o.Ref != "" && !validRef(o.Ref) {
		return "", nil, refuse("%q is not a branch or tag name", o.Ref)
	}
	if o.Ref != "" && src.kind != "git" {
		return "", nil, refuse("a branch or tag applies to git addresses only")
	}
	if o.Root == "" {
		if o.Root, err = DefaultRoot(); err != nil {
			return "", nil, err
		}
	}
	root, err := filepath.Abs(o.Root)
	if err != nil {
		return "", nil, err
	}
	dir = filepath.Join(append([]string{root}, src.segments...)...)
	lock := SharedLock
	if lock == nil {
		lock = processLock
	}
	if release, err = lock(ctx, dir); err != nil {
		return "", nil, err
	}
	if src.kind == "git" {
		err = fetchGit(ctx, src, root, dir, o.Ref)
	} else {
		err = fetchBucket(ctx, src, dir)
	}
	if err != nil {
		release()
		return "", nil, err
	}
	return dir, release, nil
}

var locks sync.Map // by folder: a channel that holds one

func processLock(ctx context.Context, dir string) (func(), error) {
	l, _ := locks.LoadOrStore(dir, make(chan struct{}, 1))
	held := l.(chan struct{})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case held <- struct{}{}:
		return func() { <-held }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// run is CombinedOutput that does not wait for ever on a process the tool left
// behind after it was cancelled.
func run(cmd *exec.Cmd) ([]byte, error) {
	cmd.WaitDelay = 5 * time.Second
	return cmd.CombinedOutput()
}

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrAddress}, args...)...)
}

func parse(arg string) (source, error) {
	src := source{kind: "git", url: arg}
	var host, repo, sshUser string
	if m := scpURL.FindStringSubmatch(arg); m != nil && !strings.Contains(arg, "://") {
		if strings.HasPrefix(m[1], "-") {
			return src, refuse("a user name cannot start with -")
		}
		src.protocol, sshUser, host, repo = "ssh", m[1], m[2], m[3]
	} else {
		u, err := url.Parse(arg)
		if err != nil {
			return src, refuse("not a valid address")
		}
		_, hasPassword := u.User.Password()
		if u.Scheme == "s3" || u.Scheme == "gs" || u.Scheme == "https" && azureHost.MatchString(u.Host) {
			return parseBucket(u)
		}
		switch u.Scheme {
		case "https":
			if u.User != nil {
				return src, refuse("leave the user name and token out of the address; git signs in with your own saved login")
			}
		case "ssh":
			if hasPassword {
				return src, refuse("leave the password out of the address; ssh uses your own key")
			}
			if sshUser = u.User.Username(); strings.HasPrefix(sshUser, "-") {
				return src, refuse("a user name cannot start with -")
			}
		case "file":
		default:
			return src, refuse("supported addresses are git (https://, ssh://, file://, user@host:path), s3://, gs:// and Azure blob storage; web pages are not")
		}
		if u.RawQuery != "" || u.Fragment != "" {
			return src, refuse("remove the ? or # part; a branch or tag is chosen separately")
		}
		src.protocol, host, repo = u.Scheme, u.Host, u.Path
	}

	if src.protocol == "file" {
		base := strings.TrimSuffix(repo[strings.LastIndex(repo, "/")+1:], ".git")
		src.segments = []string{"local", safeSegment(base) + "-" + hash(arg)}
		return src, nil
	}
	if host == "" || strings.HasPrefix(host, "-") || strings.HasPrefix(repo, "-") {
		return src, refuse("the host is missing or starts with -")
	}
	// Over ssh another user's paths may be relative to their own home, so
	// their copies are apart from each other's. "git" is what hosting services
	// use for everyone, and shares the folder of the https address.
	account := ""
	if src.protocol == "ssh" {
		user, absolute := sshUser, strings.HasPrefix(repo, "/")
		if user != "" && user != "git" {
			account = user
			if absolute {
				account += "/"
			}
		}
	}
	repo = strings.TrimSuffix(strings.Trim(repo, "/"), ".git")
	if repo == "" {
		return src, refuse("the repository is missing")
	}
	segments := append([]string{strings.ToLower(host)}, strings.Split(repo, "/")...)
	for i, s := range segments {
		if s == "" || s == "." || s == ".." || strings.Contains(s, `\`) {
			return src, refuse("the path cannot hold empty, . or .. parts")
		}
		segments[i] = safeSegment(s)
	}
	if account != "" {
		segments[len(segments)-1] += "-" + hash(account)
	}
	src.segments = segments
	return src, nil
}

var (
	unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._~-]`)
	// Names Windows keeps for devices, with or without an extension.
	deviceName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\..*)?$`)
)

// safeSegment makes s a folder name on every system. A name that had to change
// carries a hash of the original, so two names do not share a folder.
func safeSegment(s string) string {
	safe := unsafeChars.ReplaceAllString(s, "_")
	if deviceName.MatchString(safe) {
		safe = "_" + safe
	}
	if strings.HasSuffix(safe, ".") {
		safe = strings.TrimRight(safe, ".") + "_"
	}
	if safe != s {
		safe += "-" + hash(s)
	}
	return safe
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:4])
}

// makeDir creates the copy's folder and reports whether it was not there.
func makeDir(dir string) (created bool, err error) {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		created = true
	} else if err != nil {
		return false, err
	}
	return created, os.MkdirAll(dir, 0o700)
}

// need reports a missing tool.
func need(tool, hint string) error {
	if _, err := exec.LookPath(tool); err != nil {
		return fmt.Errorf("%s was not found: %s", tool, hint)
	}
	return nil
}
