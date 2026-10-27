package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/recovery"
	"github.com/nusapuksic/story/internal/reviewlog"
)

func newRecoverCmd() *cobra.Command {
	return &cobra.Command{Use: "recover", Short: "Recover an interrupted replacement import", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		release, err := reviewlog.LockProject(flags.projectDir)
		if err != nil {
			return fmt.Errorf("lock project for recovery: %w", err)
		}
		defer release()
		if err := recovery.Recover(flags.projectDir); err != nil {
			return err
		}
		if !flags.jsonOut {
			info("Recovered interrupted replacement import")
		}
		return nil
	}}
}
