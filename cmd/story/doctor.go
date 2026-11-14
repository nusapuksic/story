package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/config"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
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

// runDoctor checks project-level health and prints a report.
func runDoctor() error {
	issues := 0
	check := func(label string, ok bool, msg string) {
		if ok {
			if !flags.quiet {
				info("  ✓ %s", label)
			}
		} else {
			issues++
			terminalOut("  ✗ %s: %s", label, msg)
		}
	}

	if !flags.quiet {
		info("Project health check:")
	}

	// Check project is valid.
	p, err := openProject()
	if err != nil {
		check("project configuration", false, err.Error())
		return fmt.Errorf("doctor: %w", err)
	}
	check("project configuration", true, "")
	contextErr := authorcontext.Validate(p.Dir)
	check("author context journal", contextErr == nil, fmt.Sprintf("%v", contextErr))
	candidateErr := candidate.Validate(p.Dir)
	check("analysis candidate journals", candidateErr == nil, fmt.Sprintf("%v", candidateErr))
	// Durable state is canonical in v0.2. The rebuildable .story index can be
	// recreated, but a missing/corrupt root database requires recovery rather
	// than silently minting new paragraph identities.
	durable, durableErr := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	check("durable story database", durableErr == nil, fmt.Sprintf("%v", durableErr))
	if durableErr == nil {
		_, metadataErr := durable.Metadata()
		check("durable project metadata", metadataErr == nil, fmt.Sprintf("%v", metadataErr))
		_ = durable.Close()
		if candidateErr == nil {
			bindingsErr := analysis.New(p).ValidatePublications()
			check("analysis candidate task bindings", bindingsErr == nil, fmt.Sprintf("%v", bindingsErr))
		}
	}

	// Check canonical directories exist.
	for _, d := range []string{project.ManuscriptDir, project.ModelDir} {
		_, statErr := os.Stat(p.Path(d))
		check(d, statErr == nil, "directory missing")
	}

	// Check manuscript is imported.
	_, tocErr := os.Stat(p.Path(project.TOCPath))
	check("manuscript imported", tocErr == nil, "run 'story import md' first")

	// Check SQLite index.
	idx, idxErr := openIndex(p)
	check("SQLite index", idxErr == nil, fmt.Sprintf("%v", idxErr))
	if idxErr == nil {
		chapters, paragraphs, cntErr := idx.Counts()
		check("manuscript indexed", cntErr == nil && chapters > 0,
			fmt.Sprintf("%d chapters, %d paragraphs", chapters, paragraphs))
		idx.Close()
	}

	if issues > 0 {
		return fmt.Errorf("doctor: %d issue(s) found", issues)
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
