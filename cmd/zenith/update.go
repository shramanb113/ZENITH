package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"time"

	"github.com/spf13/cobra"
)

const (
	githubReleasesURL = "https://api.github.com/repos/shramanb113/ZENITH/releases/latest"
	releasesPage      = "https://github.com/shramanb113/ZENITH/releases/latest"
	installTarget     = "github.com/shramanb113/ZENITH/cmd/zenith@latest"
)

// versionCheckerFn fetches the latest release tag from GitHub.
// Replaced in tests to avoid network calls.
var versionCheckerFn = fetchLatestVersion

// goInstallFn runs go install. Replaced in tests to avoid spawning a process.
var goInstallFn = runGoInstall

var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update ZENITH to the latest release",
	Long: `Checks GitHub for a newer release.

A build with the built-in model is updated by downloading the new release:
go install cannot build it, because the model files are not in the Go module.
A keyword-only build (CGO_ENABLED=0) is updated with go install, which needs
go in PATH. Index data is preserved either way.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runUpdate()
	},
}

func runUpdate() error {
	printHeader("update", "checking for new release")

	latest, err := versionCheckerFn()
	if err != nil {
		fmt.Printf("  %s  could not check for updates: %v\n", yellow("!"), err)
		fmt.Printf("  %s\n\n", muted("proceeding with install anyway..."))
	} else {
		fmt.Printf("  %s  %s\n", muted("current"), version)
		fmt.Printf("  %s  %s\n\n", muted("latest "), latest)

		if version != "dev" && version == latest {
			fmt.Printf("  %s  already up to date (%s)\n\n", green("✓"), version)
			return nil
		}
		if version == "dev" {
			fmt.Printf("  %s\n\n", muted("development build — skipping version comparison"))
		}
	}

	if hasBuiltInModel {
		printDivider()
		printFooter("download the new release: "+releasesPage, "go install would replace this with a keyword-only build")
		return nil
	}

	fmt.Printf("  %s  go install %s\n\n", muted("running"), muted(installTarget))
	if err := goInstallFn(); err != nil {
		return err
	}

	printDivider()
	if latest != "" && version != latest {
		printFooter("updated to "+latest, "restart zenith to use the new version")
	} else {
		printFooter("updated to latest release")
	}
	return nil
}

func fetchLatestVersion() (string, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest(http.MethodGet, githubReleasesURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("GitHub API unreachable: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub API returned %d", resp.StatusCode)
	}

	var payload struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("could not parse GitHub response: %w", err)
	}
	return payload.TagName, nil
}

func runGoInstall() error {
	goPath, err := exec.LookPath("go")
	if err != nil {
		return fmt.Errorf("go not found in PATH.\nInstall Go from https://go.dev/dl/ then re-run")
	}

	cmd := exec.Command(goPath, "install", installTarget)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// Bypass the Go module proxy so the install always fetches the latest
	// commit directly from GitHub instead of a potentially stale cached version.
	cmd.Env = append(os.Environ(), "GOPROXY=direct", "GONOSUMDB=*", "CGO_ENABLED=0")
	return cmd.Run()
}
