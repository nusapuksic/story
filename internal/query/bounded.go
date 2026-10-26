package query

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/store"
)

const (
	TriageTemplateVersion  = "ask_triage_v2"
	BoundedTemplateVersion = "ask_bounded_v1"
	triageThreshold        = 0.85
	answerThreshold        = 0.85
	boundedStateMaxBytes   = 9000
	triageSummaryMaxBytes  = 1200
)

// RouteEvent is an ephemeral audit event. It is not included in the public
// answer and does not modify the indexed manuscript.
type RouteEvent struct {
	Stage          string
	Route          string
	Reason         string
	Model          string
	Choice         string
	Confidence     float64
	Probability    float64
	StateTruncated bool
}

func emitRoute(opts Options, event RouteEvent) {
	if opts.OnRoute != nil {
		opts.OnRoute(event)
	}
}

func triageQuestion(ctx context.Context, question string, opts Options) bool {
	if opts.Decider == nil || strings.TrimSpace(opts.DecisionModel) == "" {
		emitRoute(opts, RouteEvent{Stage: "triage", Route: "discussion", Reason: "decision_unavailable"})
		return false
	}
	state := map[string]any{"question": question, "mode": opts.Mode, "chapter_scope": opts.ChapterID, "domain": "book"}
	if summary, ok := triageSummary(opts.Summaries, opts.ChapterID); ok {
		state["summary"] = summary
	}
	request := decision.Request{
		Model: opts.DecisionModel,
		State: state,
		Questions: map[string]decision.Question{
			TriageTemplateVersion: {Type: "choice", Instructions: "This is a reader's question about a book. Classify only the shape of the question. The optional summary provides orientation, not evidence for an answer. Bounded means a yes/no proposition or a finite classification with explicit or code-supplied candidate labels. Do not answer the question or judge whether its proposition is true. If unclear, choose uncertain.", Criteria: []string{"bounded", "open_ended", "uncertain"}},
		},
	}
	response, err := opts.Decider.Decide(ctx, request)
	if err != nil || response.StateTruncated {
		reason := "decision_error"
		if response.StateTruncated {
			reason = "state_truncated"
		}
		emitRoute(opts, RouteEvent{Stage: "triage", Route: "discussion", Reason: reason, Model: response.Model, StateTruncated: response.StateTruncated})
		return false
	}
	choice, ok := checkedChoice(response, TriageTemplateVersion, []string{"bounded", "open_ended", "uncertain"})
	if !ok {
		emitRoute(opts, RouteEvent{Stage: "triage", Route: "discussion", Reason: "invalid_response", Model: response.Model})
		return false
	}
	probability := choice.Probabilities[choice.Choice]
	bounded := choice.Choice == "bounded" && choice.Confidence >= triageThreshold && probability >= triageThreshold
	name, reason := "discussion", "open_or_uncertain"
	if bounded {
		name, reason = "bounded", "confidence_gate_passed"
	}
	if choice.Choice == "bounded" && !bounded {
		reason = "confidence_gate_failed"
	}
	emitRoute(opts, RouteEvent{Stage: "triage", Route: name, Reason: reason, Model: response.Model, Choice: choice.Choice, Confidence: choice.Confidence, Probability: probability})
	return bounded
}

func triageSummary(summaries []SummaryContext, chapterID string) (map[string]string, bool) {
	wantedType := "book_summary"
	if chapterID != "" {
		wantedType = "chapter_summary"
	}
	for _, candidate := range summaries {
		if candidate.RecordType != wantedType || (chapterID != "" && candidate.ChapterID != chapterID) {
			continue
		}
		summary := strings.Join(strings.Fields(candidate.Summary), " ")
		if summary == "" {
			continue
		}
		if len(summary) > triageSummaryMaxBytes {
			limit := triageSummaryMaxBytes - len("...")
			cut := 0
			for cut < len(summary) {
				_, size := utf8.DecodeRuneInString(summary[cut:])
				if cut+size > limit {
					break
				}
				cut += size
			}
			summary = strings.TrimSpace(summary[:cut]) + "..."
		}
		return map[string]string{"type": wantedType, "text": summary}, true
	}
	return nil, false
}

func checkedChoice(response decision.Response, id string, labels []string) (decision.Answer, bool) {
	if response.StateTruncated || response.DoneReason != "decide" || strings.TrimSpace(response.Model) == "" || len(response.Answers) != 1 {
		return decision.Answer{}, false
	}
	answer, ok := response.Answers[id]
	if !ok || answer.Type != "choice" || !validUnit(answer.Confidence) || len(answer.Probabilities) != len(labels) {
		return decision.Answer{}, false
	}
	sum, found := 0.0, false
	for _, label := range labels {
		if answer.Choice == label {
			found = true
		}
		p, exists := answer.Probabilities[label]
		if !exists || !validUnit(p) {
			return decision.Answer{}, false
		}
		sum += p
	}
	return answer, found && math.Abs(sum-1) <= 0.02
}

func validUnit(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

type boundedTask struct {
	labels  []string
	display map[string]string
	yesNo   bool
}

var yesNoStart = regexp.MustCompile(`(?i)^\s*(?:is|are|was|were|do|does|did|has|have|had|can|could|will|would|should)\b`)
var twoChoiceEnding = regexp.MustCompile(`(?i)\b([a-z][a-z-]*)\s+or\s+([a-z][a-z-]*)\s*\?$`)

func buildBoundedTask(question string, packet evidencePacket) (boundedTask, bool) {
	q := strings.TrimSpace(question)
	if yesNoStart.MatchString(q) {
		if matches := twoChoiceEnding.FindStringSubmatch(q); len(matches) == 3 {
			first, second := strings.ToLower(matches[1]), strings.ToLower(matches[2])
			if first != second && first != "yes" && second != "no" && first != "unknown" && second != "unknown" {
				return boundedTask{labels: []string{first, second, "unknown"}, display: map[string]string{first: matches[1], second: matches[2]}}, true
			}
		}
	}
	if yesNoStart.MatchString(q) {
		return boundedTask{labels: []string{"yes", "no", "unknown"}, yesNo: true}, true
	}
	// This classification has candidates supplied by compiled, code-owned
	// character records. Arbitrary labels from a model are never accepted.
	normalized := normalizeQuestionText(q)
	if strings.Contains(normalized, "main character") || strings.Contains(normalized, "protagonist") {
		if strings.HasPrefix(normalized, "who is ") || strings.HasPrefix(normalized, "which character is ") {
			if len(packet.CharacterRoles) > 12 {
				return boundedTask{}, false
			}
			labels := make([]string, 0, len(packet.CharacterRoles)+1)
			display := make(map[string]string)
			for _, role := range packet.CharacterRoles {
				id, name := characterRoleRecordID(role), strings.TrimSpace(role.CanonicalName)
				if id == "" || name == "" {
					continue
				}
				if _, exists := display[id]; exists {
					continue
				}
				labels = append(labels, id)
				display[id] = name
			}
			if len(labels) >= 2 {
				labels = append(labels, "unknown")
				return boundedTask{labels: labels, display: display}, true
			}
		}
	}
	return boundedTask{}, false
}

func answerBounded(ctx context.Context, question string, opts Options, packet evidencePacket) (*Answer, bool, string) {
	mainCharacterQuestion := strings.Contains(normalizeQuestionText(question), "main character") || strings.Contains(normalizeQuestionText(question), "protagonist")
	if mainCharacterQuestion && opts.ChapterID != "" {
		return nil, false, "chapter_scoped_role_candidates_unavailable"
	}
	if mainCharacterQuestion && opts.ChapterID == "" && len(opts.CharacterRoles) > 0 && len(opts.CharacterRoles) <= 12 {
		// The generic retrieval intent can omit role records. For this one
		// finite-label task, use the complete compiled role set instead.
		packet.CharacterRoles = opts.CharacterRoles
		packet.Paragraphs = nil
		packet.SceneCards = nil
		packet.Summaries = nil
	}
	if len(packet.CharacterRoles) > 0 && len(packet.CharacterRoles) != len(opts.CharacterRoles) && (strings.Contains(normalizeQuestionText(question), "main character") || strings.Contains(normalizeQuestionText(question), "protagonist")) {
		return nil, false, "incomplete_candidate_set"
	}
	task, ok := buildBoundedTask(question, packet)
	if !ok {
		return nil, false, "unsupported_bounded_task"
	}
	if len(packet.Paragraphs) == 0 && len(packet.SceneCards) == 0 && len(packet.Summaries) == 0 && len(packet.CharacterRoles) == 0 {
		return &Answer{Answer: "I can't determine that from the available manuscript context.", Uncertainties: []string{"No supporting manuscript evidence was available."}, PromptVersion: BoundedTemplateVersion}, true, ""
	}
	state, ok := compactBoundedState(question, opts, packet)
	if !ok {
		return nil, false, "evidence_packet_too_large"
	}
	request := decision.Request{Model: opts.DecisionModel, State: state, Questions: map[string]decision.Question{
		BoundedTemplateVersion: {Type: "choice", Instructions: "Answer from supplied manuscript context only. Select unknown when support is missing or ambiguous. Absence of evidence does not establish no. Select only one supplied label; never invent a label. Classify the proposition in the question, not the whole story.", Criteria: task.labels},
	}}
	response, err := opts.Decider.Decide(ctx, request)
	if err != nil || response.StateTruncated {
		reason := "decision_error"
		if response.StateTruncated {
			reason = "state_truncated"
		}
		emitRoute(opts, RouteEvent{Stage: "bounded_answer", Route: "discussion", Reason: reason, Model: response.Model, StateTruncated: response.StateTruncated})
		return nil, false, reason
	}
	choice, valid := checkedChoice(response, BoundedTemplateVersion, task.labels)
	if !valid {
		emitRoute(opts, RouteEvent{Stage: "bounded_answer", Route: "discussion", Reason: "invalid_response", Model: response.Model})
		return nil, false, "invalid_response"
	}
	probability := choice.Probabilities[choice.Choice]
	answer := &Answer{PromptVersion: BoundedTemplateVersion}
	if choice.Choice == "unknown" || choice.Confidence < answerThreshold || probability < answerThreshold {
		answer.Answer = "I can't determine that from the available manuscript context."
		answer.Uncertainties = []string{"The available context does not support a confident answer."}
		emitRoute(opts, RouteEvent{Stage: "bounded_answer", Route: "bounded", Reason: "uncertain_answer", Model: response.Model, Choice: choice.Choice, Confidence: choice.Confidence, Probability: probability})
		return answer, true, ""
	}
	if task.yesNo {
		if choice.Choice == "yes" {
			answer.Answer = "Yes."
		} else {
			answer.Answer = "No."
		}
	} else {
		name, exists := task.display[choice.Choice]
		if !exists {
			return nil, false, "unknown_candidate"
		}
		if name != "" {
			name = strings.ToUpper(name[:1]) + name[1:]
		}
		answer.Answer = fmt.Sprintf("%s.", name)
	}
	emitRoute(opts, RouteEvent{Stage: "bounded_answer", Route: "bounded", Reason: "answered", Model: response.Model, Choice: choice.Choice, Confidence: choice.Confidence, Probability: probability})
	return answer, true, ""
}

func compactBoundedState(question string, opts Options, packet evidencePacket) (map[string]any, bool) {
	// Preserve the selected records. If they cannot fit, return to the
	// discussion route rather than asking for a definitive choice from an
	// incomplete evidence set.
	paragraphs := packet.Paragraphs
	if opts.ChapterID != "" {
		chapterParagraphs := make([]store.ParagraphRow, 0, len(paragraphs))
		for _, paragraph := range paragraphs {
			if paragraph.ChapterID == opts.ChapterID {
				chapterParagraphs = append(chapterParagraphs, paragraph)
			}
		}
		paragraphs = chapterParagraphs
	}
	cards := packet.SceneCards
	summaries := packet.Summaries
	roles := packet.CharacterRoles
	if opts.ChapterID != "" {
		roles = nil
		chapterSummaries := make([]SummaryContext, 0, len(summaries))
		for _, summary := range summaries {
			if summary.RecordType == "chapter_summary" && summary.ChapterID == opts.ChapterID {
				chapterSummaries = append(chapterSummaries, summary)
			}
		}
		summaries = chapterSummaries
	}
	if len(paragraphs) == 0 && len(cards) == 0 && len(summaries) == 0 && len(roles) == 0 {
		return nil, false
	}
	if len(paragraphs) > 8 || len(cards) > 4 || len(summaries) > 2 || len(roles) > 12 {
		return nil, false
	}
	compactParagraphs := func() []map[string]string {
		out := make([]map[string]string, 0, len(paragraphs))
		for _, p := range paragraphs {
			out = append(out, map[string]string{"id": p.ID, "chapter": p.ChapterID, "text": p.Text})
		}
		return out
	}
	compactCards := func() []map[string]string {
		out := make([]map[string]string, 0, len(cards))
		for _, c := range cards {
			out = append(out, map[string]string{"id": c.SceneID, "title": c.Title, "summary": c.Summary})
		}
		return out
	}
	state := map[string]any{"question": question, "mode": opts.Mode, "chapter_scope": opts.ChapterID, "summaries": summaries, "character_roles": roles, "scene_cards": compactCards(), "paragraphs": compactParagraphs()}
	encoded, err := json.Marshal(state)
	return state, err == nil && len(encoded) <= boundedStateMaxBytes
}
