package compiler_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/compiler"
	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/provider"
)

type fullCompileDecider struct{}

func (fullCompileDecider) CheckReady(context.Context, string) (string, error) {
	return "laya:en", nil
}
func (fullCompileDecider) Models(context.Context) ([]decision.ModelInfo, error) {
	return nil, nil
}
func (fullCompileDecider) Decide(_ context.Context, req decision.Request) (decision.Response, error) {
	answers := make(map[string]decision.Answer, len(req.Questions))
	for id, question := range req.Questions {
		criteria, _ := question.Criteria.(map[string]string)
		chosen := ""
		switch id {
		case "prominence":
			chosen = "principal"
		case "function":
			chosen = "protagonist"
		default:
			for label := range criteria {
				chosen = label
				break
			}
		}
		probabilities := make(map[string]float64, len(criteria))
		for label := range criteria {
			if label == chosen {
				probabilities[label] = 1
			}
		}
		answers[id] = decision.Answer{Type: "choice", Choice: chosen, Confidence: 1, Probabilities: probabilities}
	}
	return decision.Response{Model: req.Model, Answers: answers, DoneReason: "decide"}, nil
}

func TestFullLayaCompileUsesDecisionRoleSnapshotForBookSummary(t *testing.T) {
	p, st := buildTestProject(t)
	p.Config.Compile.SceneDetection = "explicit"
	p.Config.Compile.VerificationMode = compiler.VerificationModeOff
	paragraphs, err := st.ParagraphsByChapter("ch-0001")
	if err != nil || len(paragraphs) == 0 {
		t.Fatalf("paragraphs: %v, %v", paragraphs, err)
	}
	fake := &fakeProvider{responseFunc: func(req provider.GenerationRequest, _ int) string {
		prompt := req.Messages[1].Content
		switch {
		case strings.Contains(prompt, "Extract a structured scene card"):
			marker := "Allowed evidence paragraph IDs:\n- "
			start := strings.Index(prompt, marker)
			if start < 0 {
				t.Fatalf("scene prompt lacks paragraph IDs")
			}
			id := strings.SplitN(prompt[start+len(marker):], "\n", 2)[0]
			return fmt.Sprintf(`{"title":"Mara acts","summary":"Mara acts.","participants":["Mara"],"entities":["Mara"],"evidence":[%q],"claims":[{"statement":"Mara acts.","evidence":[%q]}]}`, id, id)
		case strings.Contains(prompt, "Summarize this chapter"):
			return fmt.Sprintf(`{"summary":"Mara acts in the chapter.","evidence":[%q]}`, paragraphs[0].ID)
		case strings.Contains(prompt, "Produce a comprehensive editorial synopsis"):
			return bookSummaryWithFinalStateFromPrompt(t, prompt, "Mara completes the book.", "Mara is resolved.")
		default:
			t.Fatalf("unexpected text LLM prompt: %s", prompt)
			return `{}`
		}
	}}
	result, err := compiler.Compile(context.Background(), p, st, compiler.Options{
		ExtractionProvider: fake,
		ExtractionModel:    "gemma4",
		DecisionClient:     fullCompileDecider{},
		DecisionModel:      "laya:en",
		VerificationMode:   compiler.VerificationModeOff,
	})
	if err != nil {
		t.Fatalf("full Laya compile: %v", err)
	}
	if result.PrincipalsBuilt != 1 || result.SummariesBuilt != 2 {
		t.Fatalf("built %d roles and %d summaries", result.PrincipalsBuilt, result.SummariesBuilt)
	}
}

func TestFullLayaCompileStopsWhenEverySceneCardHasWrongShape(t *testing.T) {
	p, st := buildTestProject(t)
	p.Config.Compile.SceneDetection = "explicit"
	p.Config.Compile.VerificationMode = compiler.VerificationModeOff
	fake := &fakeProvider{response: `{"story":"A wrapper","scene_cards":[{"scene":"one","summary":"A scene."}]}`}
	_, err := compiler.Compile(context.Background(), p, st, compiler.Options{
		ExtractionProvider: fake,
		ExtractionModel:    "gemma4",
		DecisionClient:     fullCompileDecider{},
		DecisionModel:      "laya:en",
		VerificationMode:   compiler.VerificationModeOff,
	})
	if err == nil || !strings.Contains(err.Error(), "only fallback or skipped cards") {
		t.Fatalf("wrong-shape response did not stop after scene cards: %v", err)
	}
	for _, req := range fake.requests {
		if strings.Contains(req.Messages[1].Content, "Summarize this chapter") {
			t.Fatal("summary LLM called after every scene card failed validation")
		}
	}
}
