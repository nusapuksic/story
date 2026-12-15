package main

import "github.com/spf13/cobra"

func newRecoverCmd() *cobra.Command {
	return &cobra.Command{Use: "recover", Short: "Recover an interrupted replacement import", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		service, err := openWorkspace(nil, nil)
		if err != nil {
			return err
		}
		if err := service.Recover(); err != nil {
			return err
		}
		if !flags.jsonOut {
			info("Recovered interrupted replacement import")
		}
		return nil
	}}
}
