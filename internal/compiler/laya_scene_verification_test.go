package compiler

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/store"
)

type sceneDecisionFake struct {
	calls  []decision.Request
	answer func(decision.Request) decision.Response
	err    error
}

func (f *sceneDecisionFake) Decide(_ context.Context, req decision.Request) (decision.Response, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return decision.Response{}, f.err
	}
	return f.answer(req), nil
}
func (*sceneDecisionFake) CheckReady(context.Context, string) (string, error) {
	return "laya:en", nil
}
func (*sceneDecisionFake) Models(context.Context) ([]decision.ModelInfo, error) {
	return []decision.ModelInfo{{Name: "laya:en"}}, nil
}

func choiceAnswer(choice string, probabilities map[string]float64) decision.Answer {
	return decision.Answer{Type: "choice", Choice: choice, Probabilities: probabilities}
}

func TestV2SceneCardRejectsWrappedOrUncitedResponse(t *testing.T) {
	paragraphs := []store.ParagraphRow{{ID: "p-1", Text: "Mara opens the door."}}
	allowed := map[string]bool{"p-1": true}
	for _, content := range []string{
		`{"story":"A draft","scene_cards":[{"scene":"door","summary":"Mara opens the door.","characters":["Mara"]}]}`,
		`{"title":"The door","summary":"Mara opens the door.","participants":["Mara"],"evidence":["p-1"]}`,
		`{"title":"The door","summary":{"plot_overview":"Mara opens the door."},"evidence":["p-1"],"claims":[{"statement":"Mara opens the door.","evidence":["p-1"]}]}`,
	} {
		if _, err := parseSceneCardResponseWithSchema(content, "sc-1", allowed, paragraphs, "run", "model", "scene-extraction-v2", true); err == nil {
			t.Fatalf("accepted v2 scene card without the required shape: %s", content)
		}
	}
	valid := `{"title":"The door","summary":"Mara opens the door.","participants":["Mara"],"evidence":["p-1"],"claims":[{"statement":"Mara opens the door.","evidence":["p-1"]}]}`
	card, err := parseSceneCardResponseWithSchema(valid, "sc-1", allowed, paragraphs, "run", "model", "scene-extraction-v2", true)
	if err != nil || len(card.Claims) != 1 || len(card.Participants) != 1 {
		t.Fatalf("valid v2 card: %#v, %v", card, err)
	}
}

func TestSceneCardCitationsStayOnClaims(t *testing.T) {
	content := `{"title":"The door","summary":"Mara opens the door.","claims":[{"statement":"Mara opens the door.","evidence":["p-1"]}]}`
	card, err := parseSceneCardResponseWithSchema(content, "sc-1", map[string]bool{"p-1": true}, nil, "run", "model", "scene-extraction-v3", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(card.Evidence) != 1 || card.Evidence[0] != "p-1" {
		t.Fatalf("derived citations = %v, want [p-1]", card.Evidence)
	}
	data, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(data, &shape); err != nil {
		t.Fatal(err)
	}
	if _, exists := shape["evidence"]; exists {
		t.Fatalf("scene card has a top-level evidence property: %s", data)
	}
	if _, exists := shape["claims"]; !exists {
		t.Fatalf("scene card lost claim citations: %s", data)
	}
	if card.SceneID != "sc-1" {
		t.Fatalf("scene link = %q, want sc-1", card.SceneID)
	}
}

func TestLegacySceneCardEvidenceMovesToClaim(t *testing.T) {
	content := `{"title":"The door","summary":"Mara opens the door.","evidence":["p-1"]}`
	card, err := parseSceneCardResponseWithSchema(content, "sc-1", map[string]bool{"p-1": true}, nil, "run", "model", "scene-extraction-v3", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(card.Claims) != 1 || len(card.Claims[0].Evidence) != 1 || card.Claims[0].Evidence[0] != "p-1" {
		t.Fatalf("legacy citations were not moved to a claim: %+v", card.Claims)
	}
	data, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(data, &shape); err != nil {
		t.Fatal(err)
	}
	if _, exists := shape["evidence"]; exists {
		t.Fatalf("legacy card retained a top-level evidence property: %s", data)
	}
}

func TestLayaBoundaryBatchesAdjacentPairsAndRespectsExplicitBreak(t *testing.T) {
	paragraphs := []store.ParagraphRow{
		{ID: "p-1", ChapterID: "ch-1", Ordinal: 1, Text: "Mara locked the cellar."},
		{ID: "p-2", ChapterID: "ch-1", Ordinal: 2, Text: "At dawn she reached the harbor."},
		{ID: "p-3", ChapterID: "ch-1", Ordinal: 3, Text: "A boat waited for her."},
	}
	fake := &sceneDecisionFake{answer: func(req decision.Request) decision.Response {
		return decision.Response{Model: "laya:en", Answers: map[string]decision.Answer{
			"p-1": choiceAnswer("break", map[string]float64{"break": 0.92, "continue": 0.08}),
			"p-2": choiceAnswer("continue", map[string]float64{"break": 0.04, "continue": 0.96}),
		}}
	}}
	scenes, err := detectScenes(context.Background(), nil, store.ChapterRow{ID: "ch-1"}, paragraphs, nil, nil, nil, "", sceneDetectConfig{Mode: sceneDetectionHybrid, DecisionClient: fake, DecisionModel: "laya:en"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 || len(fake.calls[0].Questions) != 2 {
		t.Fatalf("calls=%d, questions=%d; want one batched decision with two questions", len(fake.calls), len(fake.calls[0].Questions))
	}
	if len(scenes) != 2 || scenes[0].BoundarySource != boundarySourceModel || scenes[0].ParagraphEnd != "p-1" {
		t.Fatalf("unexpected boundary result: %+v", scenes)
	}

	fake.calls = nil
	scenes, err = detectScenes(context.Background(), nil, store.ChapterRow{ID: "ch-1"}, paragraphs, nil, []int{2}, nil, "", sceneDetectConfig{Mode: sceneDetectionHybrid, DecisionClient: fake, DecisionModel: "laya:en"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(scenes) != 2 || scenes[0].BoundarySource != boundarySourceExplicit {
		t.Fatalf("explicit break should win: %+v", scenes)
	}
	if len(fake.calls) != 1 || len(fake.calls[0].Questions) != 1 {
		t.Fatalf("explicit pair should not be sent to Laya: %+v", fake.calls)
	}
}

func TestLayaBoundaryLeavesOversizedCompletePairToFallback(t *testing.T) {
	paragraphs := []store.ParagraphRow{{ID: "p-1", Ordinal: 1, Text: strings.Repeat("long complete paragraph ", 80)}, {ID: "p-2", Ordinal: 2, Text: "Next."}}
	fake := &sceneDecisionFake{answer: func(req decision.Request) decision.Response {
		t.Fatal("oversized pair was sent")
		return decision.Response{}
	}}
	scenes, err := detectScenes(context.Background(), nil, store.ChapterRow{ID: "ch-1"}, paragraphs, nil, nil, nil, "", sceneDetectConfig{Mode: sceneDetectionHybrid, DecisionClient: fake, DecisionModel: "laya:en"}, nil)
	if err != nil || len(scenes) != 1 || len(fake.calls) != 0 {
		t.Fatalf("oversized fallback scenes=%+v calls=%d err=%v", scenes, len(fake.calls), err)
	}
}

func TestLayaVerificationRequiresEveryClaimAndCardConsistency(t *testing.T) {
	paragraphs := []store.ParagraphRow{{ID: "p-1", Text: "Mara hid the letter beneath the stove."}}
	card := SceneCardRecord{SceneID: "sc-1", Summary: "Mara hides the letter.", Evidence: []string{"p-1"}, Claims: []SceneClaim{{Statement: "Mara hid the letter.", Evidence: []string{"p-1"}}}}
	fake := &sceneDecisionFake{answer: func(req decision.Request) decision.Response {
		if _, ok := req.Questions["support"]; ok {
			return decision.Response{Model: "laya:en", Answers: map[string]decision.Answer{
				"support":       choiceAnswer("supported", map[string]float64{"supported": 0.98, "unsupported": 0.01, "uncertain": 0.01}),
				"overstatement": choiceAnswer("accurate", map[string]float64{"accurate": 0.98, "overstated": 0.01, "uncertain": 0.01}),
			}}
		}
		return decision.Response{Model: "laya:en", Answers: map[string]decision.Answer{"consistency": choiceAnswer("consistent", map[string]float64{"consistent": 0.98, "inconsistent": 0.01, "uncertain": 0.01})}}
	}}
	v, err := verifySceneCardWithDecision(context.Background(), nil, card, paragraphs, nil, "", sceneDetectConfig{DecisionClient: fake, DecisionModel: "laya:en"}, nil)
	if err != nil || v.DecisionStatus != "verified" || !v.Supported || len(fake.calls) != 2 {
		t.Fatalf("verification=%+v calls=%d err=%v", v, len(fake.calls), err)
	}
	if v.DecisionStatus == "accepted" {
		t.Fatal("decision model must never grant author acceptance")
	}
}

func TestLayaVerificationDoesNotPromoteUncertainOrUnsupportedClaim(t *testing.T) {
	paragraphs := []store.ParagraphRow{{ID: "p-1", Text: "Mara hid the letter beneath the stove."}}
	card := SceneCardRecord{SceneID: "sc-1", Summary: "Mara burns the letter.", Evidence: []string{"p-1"}, Claims: []SceneClaim{{Statement: "Mara burned the letter.", Evidence: []string{"p-1"}}}}
	probability := 0.55
	fake := &sceneDecisionFake{answer: func(req decision.Request) decision.Response {
		return decision.Response{Model: "laya:en", Answers: map[string]decision.Answer{
			"support":       choiceAnswer("uncertain", map[string]float64{"supported": 0.1, "unsupported": probability, "uncertain": 0.9 - probability}),
			"overstatement": choiceAnswer("uncertain", map[string]float64{"accurate": 0.2, "overstated": 0.3, "uncertain": 0.5}),
		}}
	}}
	v, err := verifySceneCardWithDecision(context.Background(), nil, card, paragraphs, nil, "", sceneDetectConfig{DecisionClient: fake, DecisionModel: "laya:en"}, nil)
	if err != nil || v.DecisionStatus != "generated" || !v.NeedsReview || v.Supported {
		t.Fatalf("uncertain result=%+v err=%v", v, err)
	}
	probability = 0.97
	v, err = verifySceneCardWithDecision(context.Background(), nil, card, paragraphs, nil, "", sceneDetectConfig{DecisionClient: fake, DecisionModel: "laya:en"}, nil)
	if err != nil || v.DecisionStatus != "rejected" || v.Supported {
		t.Fatalf("unsupported result=%+v err=%v", v, err)
	}
}

func TestSceneCardClaimsRejectUnknownEvidence(t *testing.T) {
	_, err := parseSceneCardResponse(`{"title":"The letter","summary":"Mara hides a letter.","evidence":["p-1"],"claims":[{"statement":"Mara hides a letter.","evidence":["p-other"]}]}`, "sc-1", map[string]bool{"p-1": true}, nil, "run", "model", "scene-extraction-v2")
	if err == nil || !strings.Contains(err.Error(), "unknown paragraph ID") {
		t.Fatalf("expected invalid claim evidence, got %v", err)
	}
}

func TestLayaDecisionServerFailureStopsCompilationButTruncationAbstains(t *testing.T) {
	paragraphs := []store.ParagraphRow{{ID: "p-1", Ordinal: 1, Text: "A room."}, {ID: "p-2", Ordinal: 2, Text: "Another room."}}
	fake := &sceneDecisionFake{err: errors.New("Ollaya unavailable")}
	cfg := sceneDetectConfig{Mode: sceneDetectionHybrid, DecisionClient: fake, DecisionModel: "laya:en"}
	_, err := detectScenes(context.Background(), nil, store.ChapterRow{ID: "ch-1"}, paragraphs, nil, nil, nil, "", cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "Ollaya unavailable") {
		t.Fatalf("expected server failure to stop scenes, got %v", err)
	}
	card := SceneCardRecord{SceneID: "sc-1", Claims: []SceneClaim{{Statement: "A room exists.", Evidence: []string{"p-1"}}}}
	_, err = verifySceneCardWithDecision(context.Background(), nil, card, paragraphs[:1], nil, "", cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "Ollaya unavailable") {
		t.Fatalf("expected server failure to stop verification, got %v", err)
	}

	fake.err = decision.ErrStateTruncated
	scenes, err := detectScenes(context.Background(), nil, store.ChapterRow{ID: "ch-1"}, paragraphs, nil, nil, nil, "", cfg, nil)
	if err != nil || len(scenes) != 1 {
		t.Fatalf("truncated boundary should abstain: scenes=%+v err=%v", scenes, err)
	}
	v, err := verifySceneCardWithDecision(context.Background(), nil, card, paragraphs[:1], nil, "", cfg, nil)
	if err != nil || v.DecisionStatus != "generated" || !v.NeedsReview {
		t.Fatalf("truncated claim should require review: verification=%+v err=%v", v, err)
	}
}
