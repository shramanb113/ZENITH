package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cobra"
)

const (
	githubReleasesURL = "https://api.github.com/repos/shramanb113/ZENITH/releases/latest"
	releasesPage      = "https://github.com/shramanb113/ZENITH/releases/latest"
)

// versionCheckerFn fetches the latest release tag from GitHub.
// Replaced in tests to avoid network calls.
var versionCheckerFn = fetchLatestVersion

var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update ZENITH to the latest release",
	Long: `Checks GitHub for a newer release and says where to download it.
Replace this binary with the new one (or unpack it and run 'zenith install').
Index data is preserved.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runUpdate()
	},
}

func runUpdate() error {
	printHeader("update", "checking for new release")

	latest, err := versionCheckerFn()
	if err != nil {
		fmt.Printf("  %s  could not check for updates: %v\n\n", yellow("!"), err)
	} else {
		fmt.Printf("  %s  %s\n", muted("current"), version)
		fmt.Printf("  %s  %s\n\n", muted("latest "), latest)
		if version != "dev" && version == latest {
			fmt.Printf("  %s  already up to date (%s)\n\n", green("✓"), version)
			return nil
		}
	}
	printDivider()
	printFooter("download the new release: " + releasesPage)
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
