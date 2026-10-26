package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/provider"
	"github.com/nusapuksic/story/internal/query"
)

// exitInsufficientEvidence is returned when the query engine cannot gather
// enough evidence to answer the question (exit code 40, per cli-spec §15).
// This constant is declared in main.go; no re-declaration needed here.

func newAskCmd() *cobra.Command {
	var (
		mode             string
		chapterID        string
		maxEvidence      int
		includeGenerated bool
	)
	cmd := &cobra.Command{
		Use:   "ask <question>",
		Short: "Ask a question grounded in manuscript context",
		Long: `Ask sends the question and brief book context to Ollaya for triage when configured.
That context uses one capped compiled book summary, or the matching chapter
summary with --chapter, when available. Otherwise triage uses the question and
book domain alone. Triage only selects the answer route and does not receive a
paragraph evidence packet.
A confident yes/no or fixed-category question receives a second decision call
with compact manuscript context. Open-ended or uncertain questions, and
unavailable decisions, use the configured discussion model.

The engine retrieves relevant scene cards and paragraphs and returns an
answer with any uncertainty.

Modes:
  recall          Factual events and explicit content  (default)
  continuity      Character knowledge and story state
  interpretation  Themes, motifs, and symbolic meaning
  style           Narrative voice and prose technique
  development     Character arcs and plot progression`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAsk(cmd.Context(), args[0], mode, chapterID, maxEvidence, includeGenerated)
		},
	}
	cmd.Flags().StringVar(&mode, "mode", "recall",
		"query mode: recall, continuity, interpretation, style, development")
	cmd.Flags().StringVar(&chapterID, "chapter", "",
		"restrict evidence to a specific chapter (e.g. ch-0001)")
	cmd.Flags().IntVar(&maxEvidence, "max-evidence", 20,
		"maximum number of paragraphs in the evidence packet")
	cmd.Flags().BoolVar(&includeGenerated, "include-generated", false,
		"include scene cards with status 'generated' (not yet verified)")
	return cmd
}

func runAsk(ctx context.Context, question, mode, chapterID string, maxEvidence int, includeGenerated bool) error {
	p, err := openProject()
	if err != nil {
		return err
	}
	st, err := openIndex(p)
	if err != nil {
		return err
	}
	defer st.Close()

	recorder, err := newAskRunRecorder(p, askRunConfig{
		Question:         question,
		Mode:             mode,
		ChapterID:        chapterID,
		MaxEvidence:      maxEvidence,
		IncludeGenerated: includeGenerated,
	})
	if err != nil {
		return err
	}
	fail := func(runErr error) error {
		finishErr := recorder.finish(runErr, "")
		if finishErr != nil {
			runErr = errors.Join(runErr, fmt.Errorf("finalize ask run: %w", finishErr))
		}
		annotated := recorder.annotateError(runErr)
		if errors.Is(runErr, query.ErrInsufficientEvidence) {
			return &insufficientEvidenceError{annotated}
		}
		return annotated
	}

	summaries, err := summaryContextForAsk(st, chapterID)
	if err != nil {
		return fail(err)
	}
	characterRoles, err := characterRoleContextForAsk(p)
	if err != nil {
		return fail(err)
	}
	excludeEntities, err := entityContextNeedsRefresh(p, chapterID)
	if err != nil {
		return fail(err)
	}
	if excludeEntities {
		// Character roles derive from the same card/entity signals. A reviewed
		// card change can stale those classifications as well.
		characterRoles = nil
	}

	opts := query.Options{
		QueryRunID:             recorder.id(),
		Mode:                   mode,
		ChapterID:              chapterID,
		MaxEvidence:            maxEvidence,
		IncludeGenerated:       includeGenerated,
		PromptsDir:             p.Path(project.PromptsDir),
		Summaries:              summaries,
		CharacterRoles:         characterRoles,
		ExcludeEntityContext:   excludeEntities,
		AskContextWindowTokens: p.Config.Ask.EffectiveContextWindowTokens(),
		AskOutputReserveTokens: p.Config.Ask.EffectiveOutputReserveTokens(),
	}
	var auditErr error
	opts.OnRoute = func(event query.RouteEvent) {
		if event.Route == "bounded" && event.Model != "" {
			auditErr = errors.Join(auditErr, recorder.setModel(event.Model))
		}
		reason := ""
		if event.Route == "discussion" && event.Stage != "discussion" {
			reason = event.Reason
		}
		auditErr = errors.Join(auditErr, recorder.recordRoute(event.Route, reason))
	}
	opts.LoadDiscussion = func() (provider.Provider, string, error) {
		prov, model, provErr := provider.ForRole(p.Config.LLM, "discussion")
		if errors.Is(provErr, provider.ErrNoProvider) {
			return nil, "", fmt.Errorf("no discussion provider configured: add [llm.roles.discussion] to story.toml")
		}
		if provErr != nil {
			return nil, "", provErr
		}
		if err := recorder.setModel(model); err != nil {
			return nil, "", fmt.Errorf("record ask model: %w", err)
		}
		return &askRecordingProvider{inner: prov, recorder: recorder}, model, nil
	}
	if p.Config.Decision.BaseURL != "" {
		client, decisionErr := decision.New(p.Config.Decision)
		if decisionErr == nil {
			decisionModel := p.Config.Decision.SelectedModel(p.Config.Language)
			if decisionModel != "" {
				if err := recorder.setDecisionModel(decisionModel); err != nil {
					return fail(fmt.Errorf("record decision model: %w", err))
				}
				opts.Decider = &askRecordingDecider{inner: client, recorder: recorder}
				opts.DecisionModel = decisionModel
			}
		} else {
			if err := recorder.recordRoute("discussion", "invalid_decision_config: "+decisionErr.Error()); err != nil {
				return fail(err)
			}
		}
	} else {
		if err := recorder.recordRoute("discussion", "decision_unconfigured"); err != nil {
			return fail(err)
		}
	}

	ans, err := query.Ask(ctx, st, nil, "", question, opts)
	if auditErr != nil {
		err = errors.Join(err, fmt.Errorf("record ask route: %w", auditErr))
	}
	if err != nil {
		return fail(err)
	}
	if err := recorder.finish(nil, ans.PromptVersion); err != nil {
		return fmt.Errorf("finalize ask run %s: %w", recorder.id(), err)
	}

	if flags.jsonOut {
		return printJSON(struct {
			*query.Answer
			RunDir string `json:"run_dir,omitempty"`
		}{Answer: ans, RunDir: recorder.runDir()})
	}

	// Human-readable output.
	info("%s", ans.Answer)
	if len(ans.Uncertainties) > 0 {
		info("\nUncertainty:")
		for _, u := range ans.Uncertainties {
			info("  %s", u)
		}
	}
	return nil
}

// insufficientEvidenceError wraps ErrInsufficientEvidence so the CLI can map
// it to exit code 40.
type insufficientEvidenceError struct{ cause error }

func (e *insufficientEvidenceError) Error() string { return e.cause.Error() }
func (e *insufficientEvidenceError) Unwrap() error { return e.cause }
