package remote

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var refChars = regexp.MustCompile(`^[A-Za-z0-9._/+-]+$`)

// validRef keeps a ref from being read as a flag or a refspec.
func validRef(ref string) bool {
	return refChars.MatchString(ref) && !strings.HasPrefix(ref, "-") &&
		!strings.HasPrefix(ref, "+") && !strings.Contains(ref, "..")
}

// fetchGit makes dir a shallow checkout of src at ref. No hooks and no
// submodules are run, and symbolic links are checked out as plain files so that
// none can lead the indexer outside dir.
func fetchGit(ctx context.Context, src source, root, dir, ref string) error {
	if err := need("git", "install git and try again"); err != nil {
		return err
	}
	if ref == "" {
		ref = "HEAD"
	}
	// One copy is never made inside or around another: updating the outer one
	// would change the inner one's files.
	for d := filepath.Dir(dir); d != root && d != filepath.Dir(d); d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return fmt.Errorf("%s already holds another repository's copy; remove it to index this one", d)
		}
	}
	gitDir := filepath.Join(dir, ".git")
	fresh := false
	if _, err := os.Stat(gitDir); errors.Is(err, fs.ErrNotExist) {
		if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
			return fmt.Errorf("%s is not a repository copy and is not empty; remove it and try again", dir)
		}
		fresh = true
	} else if err != nil {
		return err
	}
	created, err := makeDir(dir)
	if err != nil {
		return err
	}

	env := gitEnv(ctx, src.protocol)
	git := func(args ...string) error {
		all := append([]string{
			"-c", "core.hooksPath=" + os.DevNull,
			"-c", "core.symlinks=false",
			"-c", "core.autocrlf=false",
			"-c", "core.fsmonitor=false",
			"-c", "core.longpaths=true",
			"-c", "submodule.recurse=false",
		}, args...)
		cmd := exec.CommandContext(ctx, "git", all...)
		cmd.Dir, cmd.Env = dir, env
		out, err := run(cmd)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("git: %s", redactOutput(string(out), ""))
		}
		return nil
	}
	// The repository is named outright on every command, so git cannot pick up
	// another one from the folders above or the environment.
	here := []string{"--git-dir=" + gitDir, "--work-tree=" + dir}

	update := func() error {
		// Every time: it changes nothing in a repository, and finishes one
		// whose first init was stopped.
		if err := git("init", "--quiet", "--template="); err != nil {
			return err
		}
		// The address is given to fetch each time, never stored in the config.
		if err := git(append(slices.Clone(here), "fetch", "--quiet", "--depth", "1", "--no-tags",
			"--no-recurse-submodules", "--", src.url, ref)...); err != nil {
			return err
		}
		if err := git(append(slices.Clone(here), "checkout", "--quiet", "--force", "--detach", "FETCH_HEAD")...); err != nil {
			return err
		}
		return git(append(slices.Clone(here), "clean", "--quiet", "--force", "-d", "-x")...)
	}
	if err := update(); err != nil {
		if fresh && created {
			_ = os.RemoveAll(dir)
		}
		if ctx.Err() != nil {
			// git was killed by us, so these locks are its own and stale.
			_ = os.Remove(filepath.Join(gitDir, "index.lock"))
			_ = os.Remove(filepath.Join(gitDir, "shallow.lock"))
		} else if msg := err.Error(); strings.Contains(msg, ".lock") && strings.Contains(msg, "File exists") {
			return fmt.Errorf("%w\nIf no other git is running there, delete %s and try again", err, dir)
		}
		return err
	}
	return nil
}

// gitEnv is the environment git runs in: limited transports, no questions
// asked, and nothing that points it at another repository.
func gitEnv(ctx context.Context, protocol string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR", "GIT_NAMESPACE":
			continue
		}
		env = append(env, kv)
	}
	// https and ssh may stand in for each other: a user's url.insteadOf often
	// rewrites one to the other.
	allow := protocol
	switch protocol {
	case "https":
		allow = "https:ssh"
	case "ssh":
		allow = "ssh:https"
	}
	env = append(env,
		"GIT_ALLOW_PROTOCOL="+allow,
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=never",
		"GIT_LFS_SKIP_SMUDGE=1",
	)
	// ssh asks for passphrases itself; batch mode makes it fail instead. A
	// caller's own ssh command is left alone.
	if protocol != "file" && os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" &&
		exec.CommandContext(ctx, "git", "config", "--get", "core.sshCommand").Run() != nil {
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	return env
}
