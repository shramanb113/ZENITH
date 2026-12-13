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
		return p, mergeMCPJSON(p, env.Exe)
	case "cursor":
		base := env.Cwd
		if global {
			base = env.Home
		}
		p := filepath.Join(base, ".cursor", "mcp.json")
		return p, mergeMCPJSON(p, env.Exe)
	case "codex":
		p := filepath.Join(env.Home, ".codex", "config.toml")
		return p, mergeCodexTOML(p, env.Exe)
	}
	return "", fmt.Errorf("unknown client %q (choose one of: %s)", client, strings.Join(installClients, ", "))
}

func mergeMCPJSON(path, exe string) error {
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
	servers["zenith"] = map[string]any{"command": exe, "args": []string{}}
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

func mergeCodexTOML(path, exe string) error {
	existing := ""
	if b, err := os.ReadFile(path); err == nil {
		existing = string(b)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if strings.Contains(existing, "[mcp_servers.zenith]") {
		return nil
	}
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		existing += "\n"
	}
	// A TOML literal string (single quotes) takes Windows backslashes as-is.
	block := fmt.Sprintf("\n[mcp_servers.zenith]\ncommand = '%s'\nargs = []\n", exe)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(existing+block), 0o644)
}

// runInstall is `zenith-mcp install [--client NAME|all] [--global]`.
func runInstall(args []string) int {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	client := fs.String("client", "all", "claude-code, cursor, codex, or all")
	global := fs.Bool("global", false, "write the user-wide config instead of this project's")
	_ = fs.Parse(args)

	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot locate this binary:", err)
		return 1
	}
	cwd, _ := os.Getwd()
	home, _ := os.UserHomeDir()
	env := installEnv{Cwd: cwd, Home: home, Exe: exe}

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
	}
	if code == 0 {
		fmt.Println("Restart your agent, then ask it to \"use the zenith tools\".")
	}
	return code
}
