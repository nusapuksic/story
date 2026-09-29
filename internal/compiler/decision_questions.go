package compiler

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/project"
	storyprompts "github.com/nusapuksic/story/internal/prompts"
	"github.com/nusapuksic/story/internal/provider"
)

const maxCustomDecisionQuestions = 4
const maxClarifiedDecisionQuestions = 8
const maxRunClarificationCalls = 4
const customQuestionTimeout = 15 * time.Second

var decisionEvidenceID = regexp.MustCompile(`(?:p-|sc-|entity-|char-)[A-Za-z0-9-]+`)
var customQuestionID = regexp.MustCompile(`^custom_[a-z0-9_]{1,32}$`)

// clarifyDecision is called only for an ambiguous template answer. A failed or
// unsafe clarification leaves that first answer unchanged, so it cannot turn
// malformed generator output into a decisive classification.
func clarifyDecision(
	ctx context.Context,
	p *project.Project,
	run *Run,
	taskID string,
	client decision.Decider,
	req decision.Request,
	first decision.Response,
	prov provider.Provider,
	textModel string,
) decision.Response {
	if client == nil || prov == nil || strings.TrimSpace(textModel) == "" || len(req.Questions) >= maxClarifiedDecisionQuestions {
		return first
	}
	if run != nil {
		// A compile can contain hundreds of ambiguous pairs. Permit a few
		// serialized clarifications, and stop after the first generator failure.
		run.clarificationMu.Lock()
		if run.clarificationDisabled || run.clarificationAttempts >= maxRunClarificationCalls {
			run.clarificationMu.Unlock()
			return first
		}
		run.clarificationAttempts++
		defer run.clarificationMu.Unlock()
	}
	loaded := loadCompilerPrompt(p, storyprompts.DecisionQuestions)
	packet, err := json.Marshal(map[string]any{
		"state": req.State, "template_questions": req.Questions, "first_answers": first.Answers,
	})
	if err != nil {
		return first
	}
	genID := taskID + "-custom-questions"
	questionCtx, cancel := context.WithTimeout(ctx, customQuestionTimeout)
	defer cancel()
	generated, timing, err := generateWithAudit(questionCtx, run, genID, prov, provider.GenerationRequest{
		Model:       textModel,
		Messages:    []provider.Message{{Role: "system", Content: loaded.Content}, {Role: "user", Content: string(packet)}},
		Temperature: 0,
		MaxTokens:   400,
		JSONMode:    true,
	})
	if err != nil {
		if run != nil {
			run.clarificationDisabled = true
		}
		recordDecisionClarificationTask(run, genID, loaded.Version, TaskStatusFailed, err.Error(), timing)
		return first
	}
	custom, err := parseCustomDecisionQuestions(generated.Content, req)
	if err != nil {
		if run != nil {
			run.clarificationDisabled = true
		}
		recordDecisionClarificationTask(run, genID, loaded.Version, TaskStatusFailed, err.Error(), timing)
		return first
	}
	recordDecisionClarificationTask(run, genID, loaded.Version, TaskStatusCompleted, "", timing)
	if len(custom) == 0 {
		return first
	}
	questions := make(map[string]decision.Question, len(req.Questions)+len(custom))
	for id, q := range req.Questions {
		questions[id] = q
	}
	for id, q := range custom {
		questions[id] = q
	}
	req.Questions = questions
	secondID := taskID + "-clarified"
	second, decisionTiming, err := decideWithAudit(ctx, run, secondID, client, req)
	if err != nil {
		recordDecisionClarificationTask(run, secondID, loaded.Version, TaskStatusFailed, err.Error(), decisionTiming)
		return first
	}
	recordDecisionClarificationTask(run, secondID, loaded.Version, TaskStatusCompleted, "", decisionTiming)
	return second
}

func recordDecisionClarificationTask(run *Run, taskID, version, status, errorText string, timing taskTiming) {
	if run == nil {
		return
	}
	record := TaskRecord{TaskID: taskID, TaskType: "decision-clarification", PromptVersion: version, Status: status, Error: errorText}
	timing.applyTo(&record)
	_ = run.recordTask(record)
}

func parseCustomDecisionQuestions(content string, original decision.Request) (map[string]decision.Question, error) {
	var raw struct {
		Questions map[string]decision.Question `json:"questions"`
	}
	if err := json.Unmarshal([]byte(stripJSONFences(content)), &raw); err != nil {
		return nil, fmt.Errorf("parse custom questions: %w", err)
	}
	if len(raw.Questions) > maxCustomDecisionQuestions || len(raw.Questions)+len(original.Questions) > maxClarifiedDecisionQuestions {
		return nil, fmt.Errorf("custom question budget exceeded")
	}
	state, _ := json.Marshal(original.State)
	allowedEvidence := make(map[string]bool)
	for _, id := range decisionEvidenceID.FindAllString(string(state), -1) {
		allowedEvidence[id] = true
	}
	allowed := allowedDecisionChoiceLabels(original.Questions)
	seen := make(map[string]bool)
	for _, q := range original.Questions {
		seen[strings.ToLower(strings.TrimSpace(fmt.Sprint(q.Instructions)))] = true
	}
	ids := make([]string, 0, len(raw.Questions))
	for id := range raw.Questions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		q := raw.Questions[id]
		if !customQuestionID.MatchString(id) || original.Questions[id].Type != "" {
			return nil, fmt.Errorf("invalid custom question ID %q", id)
		}
		instruction, ok := q.Instructions.(string)
		instruction = strings.TrimSpace(instruction)
		if !ok || instruction == "" || len([]rune(instruction)) > 240 || seen[strings.ToLower(instruction)] {
			return nil, fmt.Errorf("invalid or duplicate custom instruction for %s", id)
		}
		for _, evidenceID := range decisionEvidenceID.FindAllString(instruction, -1) {
			if !allowedEvidence[evidenceID] {
				return nil, fmt.Errorf("custom question %s invented evidence ID %s", id, evidenceID)
			}
		}
		switch q.Type {
		case "noul":
			if q.Criteria != nil {
				return nil, fmt.Errorf("custom noul question %s cannot add criteria", id)
			}
		case "choice":
			labels, valid := customChoiceLabels(q.Criteria)
			if !valid || len(labels) < 2 || len(labels) > 5 {
				return nil, fmt.Errorf("invalid custom choice criteria for %s", id)
			}
			for _, label := range labels {
				if !allowed[label] {
					return nil, fmt.Errorf("custom question %s invented option %q", id, label)
				}
			}
		default:
			return nil, fmt.Errorf("unsupported custom question type %q", q.Type)
		}
		seen[strings.ToLower(instruction)] = true
	}
	return raw.Questions, nil
}

func allowedDecisionChoiceLabels(questions map[string]decision.Question) map[string]bool {
	out := make(map[string]bool)
	for _, q := range questions {
		if q.Type != "choice" {
			continue
		}
		labels, _ := customChoiceLabels(q.Criteria)
		for _, label := range labels {
			out[label] = true
		}
	}
	return out
}

func customChoiceLabels(criteria any) ([]string, bool) {
	switch value := criteria.(type) {
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			label, ok := item.(string)
			if !ok || strings.TrimSpace(label) == "" {
				return nil, false
			}
			out = append(out, label)
		}
		return out, true
	case []string:
		return value, true
	case map[string]any:
		out := make([]string, 0, len(value))
		for label := range value {
			out = append(out, label)
		}
		return out, true
	case map[string]string:
		out := make([]string, 0, len(value))
		for label := range value {
			out = append(out, label)
		}
		return out, true
	default:
		return nil, false
	}
}
