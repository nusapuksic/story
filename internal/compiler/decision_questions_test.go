package compiler

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/provider"
)

type emptyQuestionProvider struct {
	provider.Provider
	calls int
}

func (p *emptyQuestionProvider) Generate(context.Context, provider.GenerationRequest) (provider.GenerationResponse, error) {
	p.calls++
	return provider.GenerationResponse{Content: "", FinishReason: "length"}, nil
}

func TestCustomDecisionQuestionsStayWithinOriginalCandidates(t *testing.T) {
	base := decision.Request{
		Model: "laya:en",
		State: "p-abc: A figure enters the room.",
		Questions: map[string]decision.Question{
			"identity": {Type: "choice", Instructions: "Are these the same character?", Criteria: []string{"same", "different", "uncertain"}},
		},
	}
	valid := `{"questions":{"custom_evidence":{"type":"choice","instructions":"Does p-abc support the same identity?","criteria":["same","different"]}}}`
	got, err := parseCustomDecisionQuestions(valid, base)
	if err != nil || len(got) != 1 {
		t.Fatalf("valid custom question: got %v, err %v", got, err)
	}
	for _, content := range []string{
		`{"questions":{"custom_evidence":{"type":"choice","instructions":"Does p-invented support the same identity?","criteria":["same","different"]}}}`,
		`{"questions":{"custom_evidence":{"type":"choice","instructions":"Does p-ab support the same identity?","criteria":["same","different"]}}}`,
		`{"questions":{"custom_evidence":{"type":"choice","instructions":"Is the person an ally?","criteria":["ally","different"]}}}`,
		`{"questions":{"custom_evidence":{"type":"choice","instructions":"Are these the same character?","criteria":["same","different"]}}}`,
	} {
		if _, err := parseCustomDecisionQuestions(content, base); err == nil {
			t.Fatalf("unsafe custom question accepted: %s", content)
		}
	}
}

func TestFailedQuestionGenerationDisablesFurtherClarification(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "novel"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	run, err := newRun(p, "compile", "", "")
	if err != nil {
		t.Fatal(err)
	}
	base := decision.Request{Model: "laya:en", State: "p-1: Mara enters.", Questions: map[string]decision.Question{
		"identity": {Type: "choice", Instructions: "Same character?", Criteria: []string{"same", "different"}},
	}}
	first := decision.Response{Model: "laya:en", Answers: map[string]decision.Answer{
		"identity": {Type: "choice", Choice: "different", Probabilities: map[string]float64{"same": .49, "different": .51}},
	}}
	text := &emptyQuestionProvider{}
	for i := 0; i < 2; i++ {
		got := clarifyDecision(context.Background(), p, run, "task", &scriptedDecider{}, base, first, text, "text-model")
		if got.Answers["identity"].Choice != "different" {
			t.Fatalf("failed clarification changed decision: %#v", got)
		}
	}
	if text.calls != 1 {
		t.Fatalf("text generation called %d times after first failure; want 1", text.calls)
	}
}
