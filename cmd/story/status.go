package main

import "github.com/spf13/cobra"

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Report project status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			service, err := openWorkspace(nil, nil)
			if err != nil {
				return err
			}
			status, err := service.Status()
			if err != nil {
				return err
			}
			if flags.jsonOut {
				return printJSON(status)
			}
			info("Title:       %s", status.Title)
			info("Project ID:  %s", status.ProjectID)
			info("Chapters:    %d", status.Chapters)
			info("Paragraphs: %d", status.Paragraphs)
			if status.LastImport != "" {
				info("Last import: %s", status.LastImport)
			} else {
				info("Last import: none")
			}
			return nil
		},
	}
}
