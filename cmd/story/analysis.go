package main

import (
	"errors"
	"fmt"
	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/spf13/cobra"
)

func newAnalysisCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "analysis", Short: "Inspect, compare, and explicitly select immutable analysis candidates"}
	cmd.AddCommand(newAnalysisListCmd(), newAnalysisShowCmd(), newAnalysisCompareCmd(), newAnalysisSelectCmd())
	return cmd
}
func newAnalysisListCmd() *cobra.Command {
	var opts analysis.AnalysisListOptions
	cmd := &cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		svc, err := openAnalysisService()
		if err != nil {
			return err
		}
		result, err := svc.ListCandidates(opts)
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(result)
		}
		for _, item := range result.Items {
			info("%s %s effective=%v review=%s freshness=%s", item.ID, item.LogicalKey, item.Effective, item.ReviewStatus, item.Freshness)
		}
		if len(result.Items) == 0 {
			info("No analysis candidates returned.")
		}
		if result.Truncated {
			info("Analysis list truncated (%s); continue with --cursor %s.", result.TruncationReason, result.NextCursor)
		}
		return nil
	}}
	cmd.Flags().StringVar(&opts.Kind, "kind", "", "filter by goal kind")
	cmd.Flags().StringVar(&opts.ChapterID, "chapter", "", "filter by chapter ID")
	cmd.Flags().StringVar(&opts.LogicalKey, "key", "", "filter by exact logical output key")
	cmd.Flags().StringVar(&opts.Cursor, "cursor", "", "signature-pinned next-page cursor")
	cmd.Flags().IntVar(&opts.MaxRecords, "max-records", 20, "maximum summaries per page")
	cmd.Flags().IntVar(&opts.MaxBytes, "max-bytes", analysis.DefaultAnalysisBytes, "maximum summary record bytes")
	return cmd
}
func newAnalysisShowCmd() *cobra.Command {
	var maxBytes int
	cmd := &cobra.Command{Use: "show <candidate-id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		svc, err := openAnalysisService()
		if err != nil {
			return err
		}
		view, err := svc.ShowCandidate(args[0], maxBytes)
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(view)
		}
		info("Candidate %s (%s): effective=%v review=%s freshness=%s", view.Candidate.ID, view.Candidate.LogicalKey, view.Effective, view.ReviewStatus, view.Freshness)
		info("Payload hash: %s", view.Candidate.PayloadHash)
		info("%s", prettyReviewJSON(view.Candidate.Payload))
		return nil
	}}
	cmd.Flags().IntVar(&maxBytes, "max-bytes", analysis.DefaultAnalysisBytes, "maximum serialized candidate bytes")
	return cmd
}
func newAnalysisCompareCmd() *cobra.Command {
	return &cobra.Command{Use: "compare <left-id> <right-id>", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		svc, err := openAnalysisService()
		if err != nil {
			return err
		}
		comparison, err := svc.CompareCandidates(args[0], args[1])
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(comparison)
		}
		if comparison.Equal {
			info("No compared fields differ.")
		}
		for _, difference := range comparison.Differences {
			info("%s:\n  left: %s\n  right: %s", difference.Field, string(difference.Left), string(difference.Right))
		}
		return nil
	}}
}
func newAnalysisSelectCmd() *cobra.Command {
	var expectedID, revision, hash, note string
	cmd := &cobra.Command{Use: "select <candidate-id>", Short: "Select an effective proposal independently of review acceptance", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		svc, err := openAnalysisService()
		if err != nil {
			return err
		}
		view, err := svc.ShowCandidate(args[0], analysis.MaxAnalysisBytes)
		if err != nil {
			return err
		}
		if view.Legacy {
			return errors.New("legacy wrappers are read-only; create a contracted analysis candidate before selection")
		}
		if !cmd.Flags().Changed("base-hash") {
			hash = view.Candidate.PayloadHash
		}
		if !cmd.Flags().Changed("expected-candidate") || !cmd.Flags().Changed("expected-revision") {
			records, err := candidate.Load(svc.Project.Dir)
			if err != nil {
				return err
			}
			selections, err := candidate.LoadSelections(svc.Project.Dir)
			if err != nil {
				return err
			}
			effective, currentRevision, found, err := candidate.EffectiveState(records, selections, view.Candidate.LogicalKey)
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("no effective proposal exists for %s", view.Candidate.LogicalKey)
			}
			if !cmd.Flags().Changed("expected-candidate") {
				expectedID = effective.ID
			}
			if !cmd.Flags().Changed("expected-revision") {
				revision = currentRevision
			}
		}
		selected, err := svc.SelectCandidate(args[0], expectedID, revision, hash, note)
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(selected)
		}
		info("Selected %s for %s (selection %s).", selected.CandidateID, selected.LogicalKey, selected.ID)
		return nil
	}}
	cmd.Flags().StringVar(&expectedID, "expected-candidate", "", "expected current effective candidate (defaults to current state)")
	cmd.Flags().StringVar(&revision, "expected-revision", "", "expected selection revision (defaults to current state)")
	cmd.Flags().StringVar(&hash, "base-hash", "", "exact target payload hash (defaults to immutable candidate hash)")
	cmd.Flags().StringVar(&note, "note", "", "selection note")
	return cmd
}
