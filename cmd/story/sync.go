package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/reviewlog"
	"github.com/nusapuksic/story/internal/store"
	"github.com/nusapuksic/story/internal/syncmanuscript"
)

// newSyncCmd keeps reconciliation explicit: loading a project never assigns
// identities or records prose edits as a side effect.
func newSyncCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Preview or reconcile edited canonical Markdown",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			p, err := openProject()
			if err != nil {
				return err
			}
			plan, err := syncmanuscript.BuildPlan(p)
			if err != nil {
				return err
			}
			if flags.jsonOut {
				if err := printJSON(plan); err != nil {
					return err
				}
			} else {
				info("Sync preview: %d preserved, %d revised, %d inserted, %d deleted", plan.Summary.Preserved, plan.Summary.Revised, plan.Summary.Inserted, plan.Summary.Deleted)
				for _, conflict := range plan.Conflicts {
					terminalErr("Conflict in %s: %s", conflict.ChapterID, conflict.Message)
				}
			}
			if len(plan.Conflicts) != 0 {
				return fmt.Errorf("%w: rerun after providing a supported explicit resolution", syncmanuscript.ErrConflict)
			}
			if dryRun {
				return nil
			}
			release, err := reviewlog.LockProject(p.Dir)
			if err != nil {
				return fmt.Errorf("lock project for sync: %w", err)
			}
			defer release()
			// Rebuild under the mutation lock so the projection never combines a
			// committed durable snapshot with an unrelated concurrent edit.
			result, err := syncmanuscript.Commit(p, plan)
			if err != nil {
				return err
			}
			if result.Committed {
				if err := store.Rebuild(p); err != nil {
					return err
				}
			}
			if !flags.jsonOut {
				if result.Committed {
					info("Synchronized manuscript (run %s)", result.RunID)
				} else {
					info("Manuscript is already synchronized (run %s)", result.RunID)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview reconciliation without changing durable state")
	return cmd
}
