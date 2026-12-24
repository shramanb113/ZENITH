package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// installEnv is where an install looks and what it registers.
type installEnv struct {
	Cwd  string // project directory (project-scoped configs)
	Home string // user's home directory (global configs)
	Exe  string // command the agent should run
	Args []string
}

var installClients = []string{"claude-code", "cursor", "codex"}

// install registers this binary as the "zenith" MCP server for client and
// returns the config file it wrote. Existing configuration is preserved and a
// repeat install is harmless. global chooses the user-wide config over the
// project's (codex has only a user-wide config).
func install(client string, env installEnv, global bool) (string, error) {
	switch client {
	case "claude-code":
		p := filepath.Join(env.Cwd, ".mcp.json")
		if global {
			p = filepath.Join(env.Home, ".claude.json")
		}
		return p, mergeMCPJSON(p, env.Exe, env.Args)
	case "cursor":
		base := env.Cwd
		if global {
			base = env.Home
		}
		p := filepath.Join(base, ".cursor", "mcp.json")
		return p, mergeMCPJSON(p, env.Exe, env.Args)
	case "codex":
		p := filepath.Join(env.Home, ".codex", "config.toml")
		return p, mergeCodexTOML(p, env.Exe, env.Args)
	}
	return "", fmt.Errorf("unknown client %q (choose one of: %s)", client, strings.Join(installClients, ", "))
}

func mergeMCPJSON(path, exe string, args []string) error {
	root := map[string]any{}
	b, err := os.ReadFile(path)
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if err == nil && len(bytes.TrimSpace(b)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber() // large integers stay as written
		if err := dec.Decode(&root); err != nil {
			return fmt.Errorf("%s is not valid JSON, leaving it alone: %w", path, err)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	servers, _ := root["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	// Running install again changes the command and the flags given, and
	// keeps every other setting of the entry.
	entry, _ := servers["zenith"].(map[string]any)
	if entry == nil {
		entry = map[string]any{}
	}
	var old []string
	if list, ok := entry["args"].([]any); ok {
		for _, a := range list {
			if v, ok := a.(string); ok {
				old = append(old, v)
			}
		}
	}
	entry["command"] = exe
	entry["args"] = mergeArgs(old, args)
	servers["zenith"] = entry
	root["mcpServers"] = servers
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(root); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return replaceFile(path, out.Bytes())
}

// replaceFile writes data beside path and renames it over, so that a client
// reading its config never sees half of it. The file's mode is kept.
func replaceFile(path string, data []byte) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // a linked config stays linked
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // gone already once renamed
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(f.Name(), mode); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func mergeCodexTOML(path, exe string, args []string) error {
	existing := ""
	if b, err := os.ReadFile(path); err == nil {
		existing = string(b)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lines := strings.SplitAfter(existing, "\n")
	start := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == "[mcp_servers.zenith]" })
	if start < 0 {
		if existing != "" && !strings.HasSuffix(existing, "\n") {
			existing += "\n"
		}
		block := "\n[mcp_servers.zenith]\ncommand = " + tomlString(exe) + "\n" + tomlArgs(args) + "\n"
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return replaceFile(path, []byte(existing+block))
	}
	command, argsAt := -1, -1
	var old []string
	for i := start + 1; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "["); i++ {
		key, value, _ := strings.Cut(strings.TrimSpace(lines[i]), "=")
		switch strings.TrimSpace(key) {
		case "command":
			command = i
		case "args":
			var ok bool
			if old, ok = parseTOMLStrings(strings.TrimSpace(value)); !ok {
				return fmt.Errorf("%s has a zenith entry this cannot rewrite: set %s there yourself", path, tomlArgs(args))
			}
			argsAt = i
		}
	}
	// set replaces line i, or adds it under the header.
	set := func(i int, text string) {
		if i < 0 {
			if !strings.HasSuffix(lines[start], "\n") {
				lines[start] += "\n"
			}
			lines[start] += text + "\n"
			return
		}
		end := lines[i][len(strings.TrimRight(lines[i], "\r\n")):]
		lines[i] = text + end
	}
	set(argsAt, tomlArgs(mergeArgs(old, args)))
	set(command, "command = "+tomlString(exe))
	return replaceFile(path, []byte(strings.Join(lines, "")))
}

func tomlArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = tomlString(a)
	}
	return "args = [" + strings.Join(quoted, ", ") + "]"
}

var tomlStringRE = regexp.MustCompile(`^\s*('[^']*'|"(?:[^"\\]|\\.)*")\s*(,|$)`)

// parseTOMLStrings reads a one-line array of strings.
func parseTOMLStrings(v string) ([]string, bool) {
	v, ok := strings.CutPrefix(v, "[")
	if !ok {
		return nil, false
	}
	if v, ok = strings.CutSuffix(v, "]"); !ok {
		return nil, false
	}
	var out []string
	for strings.TrimSpace(v) != "" {
		m := tomlStringRE.FindStringSubmatch(v)
		if m == nil {
			return nil, false
		}
		s := m[1][1 : len(m[1])-1]
		if m[1][0] == '"' {
			if err := json.Unmarshal([]byte(m[1]), &s); err != nil {
				return nil, false
			}
		}
		out = append(out, s)
		v = v[len(m[0]):]
	}
	return out, true
}

// mergeArgs applies the flags of a new install to those already configured:
// a flag given again replaces the old value, --allow-dir folders add up, and
// leaving the API embedder drops its settings.
func mergeArgs(old, add []string) []string {
	type flagValue struct{ name, value string }
	split := func(args []string) (out []flagValue) {
		for i := 0; i < len(args); i++ {
			name, value, has := strings.Cut(args[i], "=")
			if !has && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				value = args[i]
			}
			out = append(out, flagValue{strings.TrimPrefix(strings.TrimPrefix(name, "-"), "-"), value})
		}
		return out
	}
	given := map[string]string{}
	for _, f := range split(add) {
		given[f.name] = f.value
	}
	leftAPI := given["embedder"] != "" && given["embedder"] != "api"
	merged := []flagValue{}
	for _, f := range split(old) {
		_, replaced := given[f.name]
		if f.name != "allow-dir" && replaced || leftAPI && (f.name == "embed-url" || f.name == "embed-model") {
			continue
		}
		merged = append(merged, f)
	}
	for _, f := range split(add) {
		if !slices.Contains(merged, f) {
			merged = append(merged, f)
		}
	}
	out := []string{}
	for _, f := range merged {
		out = append(out, "--"+f.name)
		if f.value != "" {
			out = append(out, f.value)
		}
	}
	return out
}

// tomlString quotes s as a TOML literal string, which takes Windows
// backslashes as they are, or as a basic string when s holds an apostrophe.
func tomlString(s string) string {
	if !strings.Contains(s, "'") {
		return "'" + s + "'"
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// dirList collects a repeated folder flag as absolute paths.
type dirList []string

func (d *dirList) String() string { return strings.Join(*d, ", ") }

func (d *dirList) Set(v string) error {
	abs, err := filepath.Abs(v)
	if err != nil {
		return err
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a folder", v)
	}
	*d = append(*d, abs)
	return nil
}

// embedderArgs returns the server arguments for install's embedder flags.
func embedderArgs(embedder, url, model string) ([]string, error) {
	if embedder != "api" && (url != "" || model != "") {
		return nil, errors.New("--embed-url and --embed-model need --embedder api")
	}
	switch embedder {
	case "":
		return nil, nil
	case "ollama", "local", "bm25":
		return []string{"--embedder", embedder}, nil
	case "api":
		if model == "" {
			return nil, errors.New("--embedder api needs --embed-model")
		}
		args := []string{"--embedder", "api"}
		if url != "" {
			args = append(args, "--embed-url", url)
		}
		return append(args, "--embed-model", model), nil
	}
	return nil, fmt.Errorf("unknown --embedder %q (ollama, api, local or bm25)", embedder)
}

// runInstall is `zenith-mcp install [--client NAME|all] [--global]
// [--embedder NAME] [--embed-url URL] [--embed-model M] [--allow-dir DIR]...
// [--no-instructions]`.
func runInstall(args []string) int {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	client := fs.String("client", "all", "claude-code, cursor, codex, or all")
	global := fs.Bool("global", false, "write the user-wide config instead of this project's")
	embedder := fs.String("embedder", "", "embedder the server should use: ollama, api, local or bm25 (default: the server's own default)")
	embedURL := fs.String("embed-url", "", "base URL for --embedder api (default https://api.openai.com)")
	embedModel := fs.String("embed-model", "", "model for --embedder api (required)")
	noInstructions := fs.Bool("no-instructions", false, "do not add usage notes to CLAUDE.md or AGENTS.md")
	var allow dirList
	fs.Var(&allow, "allow-dir", "folder index_folder may read (repeatable)")
	_ = fs.Parse(args)

	serverArgs, err := embedderArgs(*embedder, *embedURL, *embedModel)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	for _, d := range allow {
		serverArgs = append(serverArgs, "--allow-dir", d)
	}

	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot locate this binary:", err)
		return 1
	}
	cwd, _ := os.Getwd()
	home, _ := os.UserHomeDir()
	env := installEnv{Cwd: cwd, Home: home, Exe: exe, Args: serverArgs}

	targets := installClients
	if *client != "all" {
		targets = []string{*client}
	}
	code := 0
	for _, c := range targets {
		p, err := install(c, env, *global || c == "codex")
		if err != nil {
			fmt.Fprintf(os.Stderr, "  x %s: %v\n", c, err)
			code = 1
			continue
		}
		fmt.Printf("  ok %s: registered ZENITH in %s\n", c, p)
		if *noInstructions {
			continue
		}
		notes, err := writeInstructions(c, env, *global || c == "codex")
		if err != nil {
			fmt.Fprintf(os.Stderr, "  x %s: could not add usage notes: %v\n", c, err)
			code = 1
		} else if notes != "" {
			fmt.Printf("  ok %s: usage notes are in %s\n", c, notes)
		}
	}
	if code == 0 && *embedder == "api" {
		fmt.Println("The key is not written to any config file: set ZENITH_EMBED_API_KEY in the environment your agent starts from.")
		fmt.Println("The text of every document and query is sent to that API.")
	}
	if code == 0 {
		fmt.Println("Restart your agent, then ask it to \"use the zenith tools\".")
	}
	return code
}
