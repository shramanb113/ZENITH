package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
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
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		if err := json.Unmarshal(b, &root); err != nil {
			return fmt.Errorf("%s is not valid JSON, leaving it alone: %w", path, err)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	servers, _ := root["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	entry := map[string]any{"command": exe, "args": append([]string{}, args...)}
	// Running install again with no flags keeps the ones already there.
	if old, ok := servers["zenith"].(map[string]any); ok && len(args) == 0 && old["args"] != nil {
		entry["args"] = old["args"]
	}
	servers["zenith"] = entry
	root["mcpServers"] = servers
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(out, '\n'), 0o644)
}

func mergeCodexTOML(path, exe string, args []string) error {
	existing := ""
	if b, err := os.ReadFile(path); err == nil {
		existing = string(b)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = tomlString(a)
	}
	argsLine := "args = [" + strings.Join(quoted, ", ") + "]"
	if strings.Contains(existing, "[mcp_servers.zenith]") {
		if len(args) > 0 && !strings.Contains(existing, argsLine) {
			return fmt.Errorf("%s already has a zenith entry: set %s there yourself", path, argsLine)
		}
		return nil
	}
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		existing += "\n"
	}
	block := "\n[mcp_servers.zenith]\ncommand = " + tomlString(exe) + "\n" + argsLine + "\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(existing+block), 0o644)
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
