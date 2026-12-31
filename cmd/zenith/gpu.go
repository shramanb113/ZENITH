package main

import (
	"fmt"

	"github.com/shramanb113/ZENITH/internal/ai/gpu"
	"github.com/spf13/cobra"
)

var gpuCmd = &cobra.Command{
	Use:   "gpu",
	Short: "Faster indexing on a graphics card (Windows)",
}

var gpuSetupCmd = &cobra.Command{
	Use:   "setup",
	Short: "Download what GPU indexing needs (about 280 MB, once)",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		r, err := gpu.Setup(cmd.Context(), func(line string) { fmt.Println(line) })
		if err != nil {
			return err
		}
		fmt.Printf("GPU indexing is on: %s\nFiles are in %s; delete that folder to turn it off.\n", r.Adapter, r.Dir)
		return nil
	},
}

func init() {
	gpuCmd.AddCommand(gpuSetupCmd)
	rootCmd.AddCommand(gpuCmd)
}
