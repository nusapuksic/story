package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/portable"
	"github.com/nusapuksic/story/internal/workspace"
)

// newBackupCmd creates an operational, recoverable copy of canonical project
// state.  The root command registers it beside the other project operations.
func newBackupCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "backup <directory>",
		Short: "Copy durable project state to an empty recovery directory",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			service, err := openWorkspace(nil, []string{args[0]})
			if err != nil {
				return err
			}
			if err := service.Backup(args[0]); err != nil {
				return err
			}
			if flags.jsonOut {
				return printJSON(map[string]string{"backup": args[0], "status": "complete"})
			}
			info("Created recovery backup in %s", args[0])
			return nil
		},
	}
}

func newExportCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "export <directory>",
		Short: "Create, verify, or restore a portable workspace export",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return runExportCreate(args[0])
		},
	}
	cmd.AddCommand(newExportCreateCmd(), newExportVerifyCmd(), newExportRestoreCmd())
	return cmd
}

func newExportCreateCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "create <directory>",
		Aliases: []string{"write"},
		Short:   "Export durable project state to an empty directory",
		Args:    cobra.ExactArgs(1),
		RunE:    func(_ *cobra.Command, args []string) error { return runExportCreate(args[0]) },
	}
}

func runExportCreate(destination string) error {
	service, err := openWorkspace(nil, []string{destination})
	if err != nil {
		return err
	}
	manifest, err := service.Export(destination)
	if err != nil {
		return err
	}
	if flags.jsonOut {
		return printJSON(manifest)
	}
	info("Created portable export in %s (%d files)", destination, len(manifest.Files))
	return nil
}

func newExportVerifyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "verify <directory>",
		Short: "Verify a portable export manifest and file hashes",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			manifest, err := portable.Verify(args[0])
			if err != nil {
				return err
			}
			if flags.jsonOut {
				return printJSON(manifest)
			}
			info("Verified portable export in %s (%d files)", args[0], len(manifest.Files))
			return nil
		},
	}
}

func newExportRestoreCmd() *cobra.Command {
	var into string
	cmd := &cobra.Command{
		Use:   "restore <directory>",
		Short: "Restore a verified export into a new empty project directory",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if into == "" {
				return fmt.Errorf("--into is required")
			}
			service, err := workspace.New(into, workspace.Options{SourceRoots: []string{args[0]}})
			if err != nil {
				return err
			}
			p, err := service.Restore(args[0])
			if err != nil {
				return err
			}
			if flags.jsonOut {
				return printJSON(map[string]string{"directory": into, "project_id": p.Config.ProjectID, "status": "restored"})
			}
			info("Restored portable export into %s", into)
			return nil
		},
	}
	cmd.Flags().StringVar(&into, "into", "", "new empty project destination")
	return cmd
}
