package main

import "github.com/spf13/cobra"

// newSyncCmd keeps reconciliation explicit and delegates its write boundary.
func newSyncCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{Use: "sync", Short: "Preview or reconcile edited canonical Markdown", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		service, err := openWorkspace(nil, nil)
		if err != nil {
			return err
		}
		result, syncErr := service.Sync(dryRun)
		if result.Plan != nil {
			plan := result.Plan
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
		}
		if syncErr != nil {
			return syncErr
		}
		if !dryRun && !flags.jsonOut {
			if result.Committed {
				info("Synchronized manuscript (run %s)", result.RunID)
			} else {
				info("Manuscript is already synchronized (run %s)", result.RunID)
			}
		}
		return nil
	}}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview reconciliation without changing durable state")
	return cmd
}
