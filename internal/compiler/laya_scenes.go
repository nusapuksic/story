package compiler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/provider"
	"github.com/nusapuksic/story/internal/store"
)

const (
	boundaryDecisionVersion = "scene-boundary-decision-v1"
	boundaryBreakThreshold  = 0.85
	// Laya's English checkpoint has a 512-token context. A complete adjacent
	// pair that does not fit this conservative character budget is left to the
	// deterministic scene splitter; paragraph text is never cut mid-sentence.
	maxBoundaryStateChars = 760
)

type boundaryDecisionPair struct {
	before store.ParagraphRow
	after  store.ParagraphRow
}

// decideSceneBoundaries asks about at most two adjacent pairs in one decision.
// Every answer refers to complete, source-addressable paragraphs. Explicit
// breaks have already been collected and take precedence.
func decideSceneBoundaries(ctx context.Context, p *project.Project, ch store.ChapterRow, paragraphs []store.ParagraphRow, explicit map[string]bool, prov provider.Provider, textModel string, cfg sceneDetectConfig, run *Run) (map[string]bool, error) {
	result := make(map[string]bool)
	if cfg.DecisionClient == nil || cfg.DecisionModel == "" {
		return result, nil
	}
	for i := 0; i < len(paragraphs)-1; {
		if explicit[paragraphs[i].ID] {
			i++
			continue
		}
		pairs := []boundaryDecisionPair{{paragraphs[i], paragraphs[i+1]}}
		state := boundaryDecisionState(pairs)
		if len([]rune(state)) > maxBoundaryStateChars {
			i++
			continue
		}
		advance := 1
		if i+2 < len(paragraphs) && !explicit[paragraphs[i+1].ID] {
			candidate := append(pairs, boundaryDecisionPair{paragraphs[i+1], paragraphs[i+2]})
			if len([]rune(boundaryDecisionState(candidate))) <= maxBoundaryStateChars {
				pairs = candidate
				state = boundaryDecisionState(pairs)
				advance = 2
			}
		}
		i += advance

		questions := make(map[string]decision.Question, len(pairs))
		for _, pair := range pairs {
			questions[pair.before.ID] = decision.Question{
				Type:         "choice",
				Instructions: fmt.Sprintf("Is there a scene boundary after %s and before %s? Judge a change of narrative time, place, viewpoint, or dramatic action; ordinary paragraph continuation stays together.", pair.before.ID, pair.after.ID),
				Criteria: map[string]string{
					"break":    "A new scene begins at the second paragraph",
					"continue": "Both paragraphs belong to the same scene",
				},
			}
		}
		taskID := ids.NewTaskID()
		req := decision.Request{
			Model: cfg.DecisionModel, State: state, Questions: questions, KeepAlive: "10m",
		}
		response, timing, err := decideWithAudit(ctx, run, taskID, cfg.DecisionClient, req)
		status, errText := TaskStatusCompleted, ""
		if err != nil {
			status, errText = TaskStatusFailed, err.Error()
		}
		if run != nil {
			task := TaskRecord{TaskID: taskID, RunID: runID(run), TaskType: "scene-boundaries-decision", ChapterID: ch.ID, Status: status, PromptVersion: boundaryDecisionVersion, Error: errText}
			timing.applyTo(&task)
			_ = run.recordTask(task)
		}
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil {
				return nil, err
			}
			if isDecisionStateTruncated(err) {
				// The server explicitly declined the whole state. Existing
				// deterministic boundaries handle this pair without text loss.
				continue
			}
			return nil, err
		}
		// Boundary questions occur at paragraph scale. Sending every uncertain
		// pair through the text LLM would dominate compile time; the existing
		// deterministic splitter handles these pairs conservatively.
		for _, pair := range pairs {
			answer, ok := response.Answers[pair.before.ID]
			if !ok || answer.Type != "choice" || answer.Choice != "break" {
				continue
			}
			if answer.Probabilities["break"] >= boundaryBreakThreshold {
				result[pair.before.ID] = true
			}
		}
	}
	return result, nil
}

func boundaryDecisionState(pairs []boundaryDecisionPair) string {
	var b strings.Builder
	b.WriteString("Adjacent manuscript paragraphs, in source order:\n")
	seen := make(map[string]bool, len(pairs)+1)
	for _, pair := range pairs {
		for _, paragraph := range []store.ParagraphRow{pair.before, pair.after} {
			if seen[paragraph.ID] {
				continue
			}
			seen[paragraph.ID] = true
			b.WriteString(paragraph.ID)
			b.WriteString(": ")
			b.WriteString(paragraph.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
