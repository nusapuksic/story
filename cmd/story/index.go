package main

import (
	"github.com/spf13/cobra"
)

func newIndexCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "index",
		Short: "Manage the rebuildable SQLite index",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "rebuild",
		Short: "Rebuild the SQLite index from the canonical project files",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			service, err := openWorkspace(nil, nil)
			if err != nil {
				return err
			}
			if err := service.RebuildIndex(); err != nil {
				return err
			}
			info("Index rebuilt from canonical project files")
			return nil
		},
	})
	return cmd
}
