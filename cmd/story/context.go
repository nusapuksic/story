package main

import (
	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/retrieval"
)

// newContextCmd provides evidence only. It deliberately never asks a model to
// summarize or answer; a host agent decides how to use the bounded packet.
func newContextCmd() *cobra.Command {
	var chapterID string
	var limit int
	cmd := &cobra.Command{
		Use:   "context <query>",
		Short: "Retrieve bounded manuscript evidence for a host agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runContext(args[0], chapterID, limit)
		},
	}
	cmd.Flags().StringVar(&chapterID, "chapter", "", "restrict evidence to a chapter")
	cmd.Flags().IntVar(&limit, "max-evidence", 20, "maximum returned paragraphs")
	return cmd
}

func runContext(query, chapterID string, limit int) error {
	p, err := openProject()
	if err != nil {
		return err
	}
	st, err := openIndex(p)
	if err != nil {
		return err
	}
	defer st.Close()
	result, err := retrieval.Search(st, query, retrieval.Options{ChapterID: chapterID, MaxParagraphs: limit, MaxSceneCards: 10, MaxSummaries: 5, MaxEntities: 10})
	if err != nil {
		return err
	}
	if flags.jsonOut {
		return printJSON(map[string]any{
			"project_id":              p.Config.ProjectID,
			"query":                   query,
			"requested_chapter_scope": chapterID,
			"searched_chapter_scope":  chapterID,
			"paragraphs":              result.Paragraphs,
			"analysis": map[string]any{
				"scene_cards": result.SceneCards,
				"summaries":   result.Summaries,
				"entities":    result.Entities,
			},
			"returned_counts":  map[string]int{"paragraphs": len(result.Paragraphs), "scene_cards": len(result.SceneCards), "summaries": len(result.Summaries), "entities": len(result.Entities)},
			"limits":           map[string]any{"max_evidence": limit, "truncated": limit > 0 && len(result.Paragraphs) >= limit},
			"missing_analysis": []string{},
		})
	}
	if len(result.Paragraphs) == 0 {
		info("No manuscript evidence found for %q. This does not establish a negative fact.", query)
		return nil
	}
	info("Evidence (%d paragraph(s)):", len(result.Paragraphs))
	for _, para := range result.Paragraphs {
		info("  [%s] (%s) %s", para.ID, para.ChapterID, truncate(para.Text, 240))
	}
	if limit > 0 && len(result.Paragraphs) >= limit {
		info("Evidence limit reached; narrow the scope or request another page before drawing a complete conclusion.")
	}
	return nil
}
