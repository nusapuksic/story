package main

import (
	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/config"
)

func newDoctorCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check project health",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDoctor()
		},
	}
	return cmd
}

// runDoctor formats the shared, nonmutating health report.
func runDoctor() error {
	service, err := openWorkspace(nil, nil)
	if err != nil {
		return err
	}
	if !flags.quiet {
		info("Project health check:")
	}
	report, healthErr := service.Health()
	for _, check := range report.Checks {
		if check.OK {
			if !flags.quiet {
				info("  ✓ %s", check.Label)
			}
		} else {
			terminalOut("  ✗ %s: %s", check.Label, check.Detail)
		}
	}
	if healthErr != nil {
		return healthErr
	}
	if !flags.quiet {
		info("All checks passed.")
	}
	return nil
}

// configShowCmd is added under "config" for §12.1 completeness.
func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Show or validate project configuration",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "show",
		Short: "Print the current project configuration",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := openProject()
			if err != nil {
				return err
			}
			if flags.jsonOut {
				return printJSON(p.Config)
			}
			cfg := p.Config
			info("Version:     %d", cfg.Version)
			info("Project ID:  %s", cfg.ProjectID)
			info("Title:       %s", cfg.Title)
			info("Language:    %s", cfg.Language)
			info("Evidence limit: %d bytes", cfg.Task.EvidenceLimitBytes)
			info("Submission limit: %d bytes", cfg.Task.SubmissionLimitBytes)
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "validate",
		Short: "Validate the project configuration",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := openProject()
			if err != nil {
				return err
			}
			if err := validateConfig(p.Config); err != nil {
				return err
			}
			info("Configuration is valid.")
			return nil
		},
	})
	return cmd
}

// validateConfig shares the same version-aware policy as project loading.
func validateConfig(cfg config.Config) error {
	return cfg.Validate()
}
