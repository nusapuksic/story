package main

import (
	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/retrieval"
)

// newContextCmd provides evidence only. It deliberately never asks a model to
// summarize or answer; a host agent decides how to use the bounded packet.
func newContextCmd() *cobra.Command {
	var chapterID, basis, cursor string
	var limit, maxBytes int
	cmd := &cobra.Command{
		Use:   "context <query>",
		Short: "Retrieve bounded manuscript evidence for a host agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runContextOptions(args[0], retrieval.EvidenceOptions{ChapterID: chapterID, Basis: basis, Cursor: cursor, MaxRecords: limit, MaxBytes: maxBytes})
		},
	}
	cmd.Flags().StringVar(&chapterID, "chapter", "", "restrict evidence to a chapter")
	cmd.Flags().IntVar(&limit, "max-evidence", 20, "maximum returned records across evidence collections")
	cmd.Flags().IntVar(&maxBytes, "max-bytes", 0, "returned record byte budget (defaults to project evidence limit)")
	cmd.Flags().StringVar(&basis, "basis", "manuscript", "manuscript, author-context, or both")
	cmd.Flags().StringVar(&cursor, "cursor", "", "signature-pinned cursor from the previous evidence page")
	return cmd
}

func runContext(query, chapterID string, limit int) error {
	return runContextOptions(query, retrieval.EvidenceOptions{ChapterID: chapterID, MaxRecords: limit})
}

func runContextOptions(query string, opts retrieval.EvidenceOptions) error {
	p, err := openProject()
	if err != nil {
		return err
	}
	result, err := analysis.New(p).Context(query, opts)
	if err != nil {
		return err
	}
	if flags.jsonOut {
		return printJSON(result)
	}
	for _, warning := range result.Warnings {
		info("Warning: %s", warning)
	}
	if result.Limits.ReturnedRecords == 0 {
		info("No evidence returned for %q. This does not establish a negative manuscript fact.", query)
	}
	for _, para := range result.ManuscriptEvidence {
		info("Manuscript [%s @ %s] (%s) %s", para.ParagraphID, para.ParagraphRevisionID, para.ChapterID, truncate(para.Text, 240))
	}
	for _, entry := range result.AuthorContext {
		info("Author context [%s @ %s] (%s) %s", entry.ID, entry.RevisionID, entry.Kind, truncate(entry.Text, 240))
	}
	for _, analysis := range result.Analysis {
		info("Analysis [%s] (%s, %s) %s", analysis.ID, analysis.Kind, analysis.Freshness, truncate(string(analysis.Payload), 240))
	}
	if result.Limits.Truncated {
		info("Evidence truncated (%s; %d records, %d bytes). Continue with --cursor %s; increase --max-bytes for an oversized record.", result.Limits.TruncationReason, result.Limits.ReturnedRecords, result.Limits.ReturnedBytes, result.NextCursor)
	}
	if len(result.MissingAnalysis) > 0 {
		info("Missing revision-bound analysis: %d output(s). Use --json for the scope inventory.", len(result.MissingAnalysis))
	}
	return nil
}
