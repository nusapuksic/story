package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/migrate"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
)

func newMigrateCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{Use: "migrate", Short: "Preview or migrate a legacy v0.1 project", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		p, err := project.OpenInspect(flags.projectDir)
		if err != nil {
			return err
		}
		if dryRun {
			preview, _, err := migrate.Inspect(p)
			if err != nil {
				return err
			}
			if flags.jsonOut {
				return printJSON(preview)
			}
			if !preview.NeedsMigration {
				info("Project is already in v0.2 format")
			} else {
				info("Migration preview: %d chapters, %d paragraphs, %d marker lines", preview.Chapters, preview.Paragraphs, preview.Markers)
			}
			return nil
		}
		release, err := reviewlog.LockProject(p.Dir)
		if err != nil {
			return fmt.Errorf("lock project for migration: %w", err)
		}
		defer release()
		preview, err := migrate.Run(p, false)
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(preview)
		}
		if preview.NeedsMigration {
			info("Migrated %d chapters and %d paragraphs to v0.2", preview.Chapters, preview.Paragraphs)
		} else {
			info("Project is already in v0.2 format")
		}
		return nil
	}}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview migration without changing the project")
	return cmd
}
