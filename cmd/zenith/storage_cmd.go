package main

import (
	"fmt"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/store/legacyimport"
	"github.com/spf13/cobra"
)

var storageCmd = &cobra.Command{
	Use:   "storage",
	Short: "Inspect or drain a legacy Pebble document journal (older versions)",
}

var storageInspectCmd = &cobra.Command{
	Use:   "inspect <id>",
	Short: "Print the journaled entry for a document ID, if one exists",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		found, err := runStorageInspect(cmd, args)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("%s: not journaled (it may still be live only in a saved segment — this command checks only the journal)", args[0])
		}
		return nil
	},
}

var storagePruneCmd = &cobra.Command{
	Use:   "prune",
	Short: "Import any legacy journal into the index and checkpoint it",
	RunE:  runStoragePrune,
}

func init() {
	addEngineFlags(storageInspectCmd)
	addEngineFlags(storagePruneCmd)
	storageCmd.AddCommand(storageInspectCmd, storagePruneCmd)
}

// runStorageInspect reads a journal that has not been imported yet. It opens it
// read-only and creates nothing.
func runStorageInspect(cmd *cobra.Command, args []string) (bool, error) {
	id := args[0]
	raw, ok, err := legacyimport.Lookup(effectiveStorageDir(), id)
	if err != nil || !ok {
		return false, err
	}
	text, vector, attrs := index.DecodeJournalValue(raw)
	fmt.Printf("id:      %s\n", id)
	fmt.Printf("text:    %s\n", text)
	fmt.Printf("attrs:   %d field(s)\n", len(attrs))
	if vector != nil {
		fmt.Printf("vector:  present, %d dims\n", len(vector))
	} else {
		fmt.Printf("vector:  not journaled (legacy entry or embedding was unavailable)\n")
	}
	if g := index.JournalGroups(raw); len(g) > 0 && len(vector) > 0 {
		fmt.Printf("groups:  %d sentence-group vectors\n", len(g)/len(vector))
	}
	return true, nil
}

// runStoragePrune opens the index, which imports a legacy journal (if one
// exists) and sets it aside, then closes it, which checkpoints the write-ahead
// log. Documents are made durable by the library's own log now, so there is
// nothing else to prune.
func runStoragePrune(cmd *cobra.Command, args []string) error {
	_, _, teardown, err := buildDB()
	if err != nil {
		return err
	}
	teardown()
	fmt.Println("Checkpointed.")
	return nil
}
