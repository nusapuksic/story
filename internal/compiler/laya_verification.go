package compiler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/provider"
	"github.com/nusapuksic/story/internal/store"
)

const (
	claimDecisionVersion  = "scene-claim-decision-v1"
	claimSupportThreshold = 0.95
	maxClaimStateChars    = 760
)

type SceneClaimDecision struct {
	Statement                string   `json:"statement"`
	Evidence                 []string `json:"evidence"`
	SupportProbability       float64  `json:"support_probability"`
	UnsupportedProbability   float64  `json:"unsupported_probability"`
	OverstatementProbability float64  `json:"overstatement_probability"`
	Model                    string   `json:"model,omitempty"`
}

func verifySceneCardWithDecision(ctx context.Context, p *project.Project, card SceneCardRecord, evidenceParagraphs []store.ParagraphRow, prov provider.Provider, textModel string, cfg sceneDetectConfig, run *Run) (SceneCardVerification, error) {
	v := SceneCardVerification{
		RunID: runID(run), Model: cfg.DecisionModel, PromptVersion: claimDecisionVersion,
		VerifiedAt: time.Now().UTC().Format(time.RFC3339), EpistemicType: "scene_card",
		SupportLevel: "unverified", NeedsReview: true, DecisionStatus: "generated",
	}
	if len(card.Claims) == 0 {
		return v, nil
	}
	byID := make(map[string]store.ParagraphRow, len(evidenceParagraphs))
	for _, paragraph := range evidenceParagraphs {
		byID[paragraph.ID] = paragraph
	}
	allSupported := true
	clearlyUnsupported := false
	for _, claim := range card.Claims {
		result := SceneClaimDecision{Statement: claim.Statement, Evidence: claim.Evidence}
		state, valid := claimDecisionState(claim, byID)
		if !valid {
			allSupported = false
			v.ClaimDecisions = append(v.ClaimDecisions, result)
			continue
		}
		taskID := ids.NewTaskID()
		req := decision.Request{
			Model: cfg.DecisionModel, State: state, KeepAlive: "10m",
			Questions: map[string]decision.Question{
				"support": {Type: "choice", Instructions: "Do the cited paragraphs support the exact factual assertion? Distinguish direct evidence, overstatement, and unsupported invention.", Criteria: map[string]string{
					"supported": "The assertion is explicitly or clearly supported by cited text", "unsupported": "The assertion contradicts or is absent from cited text", "uncertain": "The cited text is insufficient to decide"}},
				"overstatement": {Type: "choice", Instructions: "Does the assertion say more than its cited evidence warrants?", Criteria: map[string]string{
					"accurate": "Wording stays within evidence", "overstated": "Wording adds unsupported certainty or details", "uncertain": "Cannot tell"}},
			},
		}
		response, timing, err := decideWithAudit(ctx, run, taskID, cfg.DecisionClient, req)
		status, errText := TaskStatusCompleted, ""
		if err != nil {
			status, errText = TaskStatusFailed, err.Error()
		}
		recordDecisionVerificationTask(run, taskID, card.SceneID, status, errText, timing)
		if err != nil {
			if errors.Is(err, context.Canceled) || (errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil) {
				return SceneCardVerification{}, err
			}
			if isDecisionStateTruncated(err) {
				allSupported = false
				v.ClaimDecisions = append(v.ClaimDecisions, result)
				continue
			}
			return SceneCardVerification{}, fmt.Errorf("verify claim in scene card %s: %w", card.SceneID, err)
		}
		if p != nil && prov != nil && response.Answers["support"].Probabilities["supported"] < claimSupportThreshold && response.Answers["support"].Probabilities["unsupported"] < claimSupportThreshold {
			response = clarifyDecision(ctx, p, run, taskID, cfg.DecisionClient, req, response, prov, textModel)
		}
		result.Model = response.Model
		v.Model = response.Model
		result.SupportProbability = response.Answers["support"].Probabilities["supported"]
		result.UnsupportedProbability = response.Answers["support"].Probabilities["unsupported"]
		result.OverstatementProbability = response.Answers["overstatement"].Probabilities["overstated"]
		accurate := response.Answers["overstatement"].Probabilities["accurate"]
		v.ClaimDecisions = append(v.ClaimDecisions, result)
		if result.UnsupportedProbability >= claimSupportThreshold || result.OverstatementProbability >= claimSupportThreshold {
			clearlyUnsupported = true
		}
		if result.SupportProbability < claimSupportThreshold || accurate < claimSupportThreshold {
			allSupported = false
		}
	}
	if clearlyUnsupported {
		v.SupportLevel = "unsupported"
		v.DecisionStatus = "rejected"
		v.NeedsReview = false
		return v, nil
	}
	if !allSupported {
		return v, nil
	}
	state := cardConsistencyState(card)
	if len([]rune(state)) > maxClaimStateChars {
		return v, nil
	}
	taskID := ids.NewTaskID()
	req := decision.Request{
		Model: cfg.DecisionModel, State: state, KeepAlive: "10m",
		Questions: map[string]decision.Question{"consistency": {
			Type: "choice", Instructions: "Are the card summary, title, participants, entities, viewpoint, locations, and unresolved questions consistent with its cited claims, without additional material factual assertions?", Criteria: map[string]string{
				"consistent": "All card fields are supported by the listed claims", "inconsistent": "A card field contradicts or adds material facts beyond the claims", "uncertain": "Cannot tell"},
		}},
	}
	response, timing, err := decideWithAudit(ctx, run, taskID, cfg.DecisionClient, req)
	status, errText := TaskStatusCompleted, ""
	if err != nil {
		status, errText = TaskStatusFailed, err.Error()
	}
	recordDecisionVerificationTask(run, taskID, card.SceneID, status, errText, timing)
	if err != nil {
		if errors.Is(err, context.Canceled) || (errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil) {
			return SceneCardVerification{}, err
		}
		if isDecisionStateTruncated(err) {
			return v, nil
		}
		return SceneCardVerification{}, fmt.Errorf("verify consistency of scene card %s: %w", card.SceneID, err)
	}
	if p != nil && prov != nil && response.Answers["consistency"].Probabilities["consistent"] < claimSupportThreshold && response.Answers["consistency"].Probabilities["inconsistent"] < claimSupportThreshold {
		response = clarifyDecision(ctx, p, run, taskID, cfg.DecisionClient, req, response, prov, textModel)
	}
	v.Model = response.Model
	v.ConsistencyProbability = response.Answers["consistency"].Probabilities["consistent"]
	if response.Answers["consistency"].Probabilities["inconsistent"] >= claimSupportThreshold {
		v.SupportLevel = "unsupported"
		v.DecisionStatus = "rejected"
		v.NeedsReview = false
	} else if v.ConsistencyProbability >= claimSupportThreshold {
		v.Supported = true
		v.SupportLevel = "explicit"
		v.DecisionStatus = "verified"
		v.NeedsReview = false
	}
	return v, nil
}

func claimDecisionState(claim SceneClaim, byID map[string]store.ParagraphRow) (string, bool) {
	if strings.TrimSpace(claim.Statement) == "" || len(claim.Evidence) == 0 {
		return "", false
	}
	var b strings.Builder
	b.WriteString("Assertion: ")
	b.WriteString(claim.Statement)
	b.WriteString("\nCited manuscript paragraphs:\n")
	for _, id := range claim.Evidence {
		paragraph, ok := byID[id]
		if !ok {
			return "", false
		}
		b.WriteString(id)
		b.WriteString(": ")
		b.WriteString(paragraph.Text)
		b.WriteByte('\n')
	}
	state := b.String()
	return state, len([]rune(state)) <= maxClaimStateChars
}

func cardConsistencyState(card SceneCardRecord) string {
	var b strings.Builder
	b.WriteString("Scene title: ")
	b.WriteString(card.Title)
	b.WriteString("\nPOV: ")
	b.WriteString(strings.Join(card.POV, "; "))
	b.WriteString("\nParticipants: ")
	b.WriteString(strings.Join(card.Participants, "; "))
	b.WriteString("\nEntities: ")
	b.WriteString(strings.Join(card.Entities, "; "))
	b.WriteString("\nLocations: ")
	b.WriteString(strings.Join(card.Locations, "; "))
	b.WriteString("\nUnresolved questions: ")
	b.WriteString(strings.Join(card.Unresolved, "; "))
	b.WriteByte('\n')
	b.WriteString("Scene summary: ")
	b.WriteString(card.Summary)
	b.WriteString("\nCited claims:\n")
	for i, claim := range card.Claims {
		fmt.Fprintf(&b, "%d. %s\n", i+1, claim.Statement)
	}
	return b.String()
}

func recordDecisionVerificationTask(run *Run, taskID, sceneID, status, errText string, timing taskTiming) {
	if run == nil {
		return
	}
	task := TaskRecord{TaskID: taskID, RunID: runID(run), TaskType: "record-verification-decision", SceneID: sceneID, RecordID: sceneID, PromptVersion: claimDecisionVersion, Status: status, Error: errText}
	timing.applyTo(&task)
	_ = run.recordTask(task)
}
