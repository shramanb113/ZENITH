package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// printIndexSummary reports what an index run did: what changed, what was left
// alone, what was cleaned up and what went wrong, so a user can tell at a
// glance that the index now matches the directory.
func printIndexSummary(s indexSummary, elapsed time.Duration) {
	printDivider()
	var parts []string
	parts = append(parts, fmt.Sprintf("%d indexed", s.Indexed))
	if s.Unchanged > 0 {
		parts = append(parts, fmt.Sprintf("%d unchanged", s.Unchanged))
	}
	if len(s.GoneSources) > 0 {
		parts = append(parts, fmt.Sprintf("%d removed (file%s gone)", len(s.GoneSources), plural(int64(len(s.GoneSources)))))
	}
	if s.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", s.Skipped))
	}
	if s.Failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", s.Failed))
	}
	mark := green("✓")
	if s.Failed > 0 {
		mark = yellow("!")
	}
	fmt.Printf("  %s  %s\n", mark, strings.Join(parts, " · "))
	listShort("removed", s.GoneSources, 5, filepath.Base)
	listShort("skipped", s.SkippedNotes, 5, func(x string) string { return x })
	listShort("failed ", s.Failures, 5, func(x string) string { return x })
	if s.Indexed == 0 && s.Unchanged == 0 && len(s.GoneSources) == 0 && s.Failed == 0 && s.Skipped == 0 {
		fmt.Println(dim("     nothing to index here (no supported files found)"))
	}
	printFooter(fmt.Sprintf("%d file%s in sync", s.Indexed+s.Unchanged, plural(int64(s.Indexed+s.Unchanged))), elapsed.Round(time.Millisecond).String())
}

func listShort(label string, items []string, max int, show func(string) string) {
	for i, it := range items {
		if i == max {
			fmt.Printf("     %s %s\n", dim(label), dim(fmt.Sprintf("… and %d more", len(items)-max)))
			return
		}
		fmt.Printf("     %s %s\n", dim(label), muted(show(it)))
	}
}
