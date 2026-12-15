package main

import "github.com/spf13/cobra"

func newProjectCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "Inspect a project or explicitly upgrade durable storage"}
	cmd.AddCommand(&cobra.Command{Use: "inspect", Short: "Inspect project health and repair requirements without changing files", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		service, err := openWorkspace(nil, nil)
		if err != nil {
			return err
		}
		inspection, err := service.Inspect()
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(inspection)
		}
		info("Directory: %s", inspection.Directory)
		if !inspection.Initialized {
			info("Project is not initialized")
			return nil
		}
		info("Project: %s (%s)", inspection.Title, inspection.ProjectID)
		if inspection.RecoveryRequired {
			info("Recovery required: story recover")
		}
		if inspection.StorageUpgradeRequired {
			info("Storage upgrade required: story project upgrade")
		}
		if inspection.ProjectionMissing || inspection.ProjectionRebuildRequired {
			info("Projection rebuild required: story index rebuild")
		}
		for _, check := range inspection.Health.Checks {
			if !check.OK {
				info("  %s: %s", check.Label, check.Detail)
			}
		}
		return nil
	}})
	cmd.AddCommand(&cobra.Command{Use: "upgrade", Short: "Apply existing durable storage migrations under the project lock", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		service, err := openWorkspace(nil, nil)
		if err != nil {
			return err
		}
		result, err := service.Upgrade()
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(result)
		}
		info("Durable storage is at schema version %d", result.SchemaVersion)
		return nil
	}})
	return cmd
}
