package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/provider"
	"github.com/nusapuksic/story/internal/query"
)

type askRunFakeProvider struct {
	resp     provider.GenerationResponse
	err      error
	requests []provider.GenerationRequest
}

type askRunFakeDecider struct {
	resp decision.Response
	err  error
}

func (f *askRunFakeDecider) Decide(_ context.Context, _ decision.Request) (decision.Response, error) {
	return f.resp, f.err
}
func (f *askRunFakeDecider) CheckReady(_ context.Context, _ string) (string, error) {
	return "laya:en", nil
}
func (f *askRunFakeDecider) Models(_ context.Context) ([]decision.ModelInfo, error) {
	return nil, nil
}

func (f *askRunFakeProvider) Health(_ context.Context) error { return f.err }
func (f *askRunFakeProvider) Models(_ context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "fake-model"}}, f.err
}
func (f *askRunFakeProvider) Capabilities(_ context.Context, _ string) (provider.Capabilities, error) {
	return provider.Capabilities{Chat: true, JSONMode: true}, f.err
}
func (f *askRunFakeProvider) Generate(_ context.Context, req provider.GenerationRequest) (provider.GenerationResponse, error) {
	f.requests = append(f.requests, req)
	return f.resp, f.err
}
func (f *askRunFakeProvider) Embed(_ context.Context, _ provider.EmbeddingRequest) (provider.EmbeddingResponse, error) {
	return provider.EmbeddingResponse{}, f.err
}

func TestAskRunRecorderWritesPromptResponseAndFailure(t *testing.T) {
	p := &project.Project{Dir: t.TempDir()}
	recorder, err := newAskRunRecorder(p, askRunConfig{
		Question:    "Where does Mara put the letter?",
		Mode:        "recall",
		MaxEvidence: 7,
	})
	if err != nil {
		t.Fatalf("newAskRunRecorder: %v", err)
	}
	if err := recorder.setModel("fake-model"); err != nil {
		t.Fatalf("setModel: %v", err)
	}

	fake := &askRunFakeProvider{resp: provider.GenerationResponse{
		Content:      "",
		FinishReason: "length",
		PromptTokens: 11,
		OutputTokens: 2,
	}}
	wrapped := &askRecordingProvider{inner: fake, recorder: recorder}
	req := provider.GenerationRequest{
		Model: "fake-model",
		Messages: []provider.Message{
			{Role: "system", Content: "system instructions"},
			{Role: "user", Content: "## Evidence paragraphs\n\n[p-1] text"},
		},
		Temperature: 0.2,
		MaxTokens:   2000,
		JSONMode:    true,
	}
	if _, err := wrapped.Generate(context.Background(), req); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	parseErr := errors.New("parse model response: model returned empty response")
	if err := recorder.finish(parseErr, ""); err != nil {
		t.Fatalf("finish: %v", err)
	}

	runDir := recorder.runDir()
	prompt, err := os.ReadFile(filepath.Join(runDir, "prompt.md"))
	if err != nil {
		t.Fatalf("read prompt.md: %v", err)
	}
	for _, want := range []string{"system instructions", "## Evidence paragraphs", "[p-1] text"} {
		if !strings.Contains(string(prompt), want) {
			t.Fatalf("prompt.md missing %q:\n%s", want, prompt)
		}
	}

	requestData, err := os.ReadFile(filepath.Join(runDir, "request.json"))
	if err != nil {
		t.Fatalf("read request.json: %v", err)
	}
	for _, want := range []string{`"model": "fake-model"`, `"json_mode": true`, `"max_tokens": 2000`} {
		if !strings.Contains(string(requestData), want) {
			t.Fatalf("request.json missing %s:\n%s", want, requestData)
		}
	}

	raw, err := os.ReadFile(filepath.Join(runDir, "raw-response.txt"))
	if err != nil {
		t.Fatalf("read raw-response.txt: %v", err)
	}
	if len(raw) != 0 {
		t.Fatalf("raw-response.txt length = %d, want 0", len(raw))
	}

	meta, err := os.ReadFile(filepath.Join(runDir, "raw-response.meta.json"))
	if err != nil {
		t.Fatalf("read raw-response.meta.json: %v", err)
	}
	for _, want := range []string{`"finish_reason": "length"`, `"prompt_tokens": 11`, `"output_tokens": 2`, `"content_bytes": 0`, `"content_empty": true`} {
		if !strings.Contains(string(meta), want) {
			t.Fatalf("response metadata missing %s:\n%s", want, meta)
		}
	}

	runData, err := os.ReadFile(filepath.Join(runDir, "run.json"))
	if err != nil {
		t.Fatalf("read run.json: %v", err)
	}
	var run askRunRecord
	if err := json.Unmarshal(runData, &run); err != nil {
		t.Fatalf("parse run.json: %v", err)
	}
	if run.Status != askRunStatusFailed {
		t.Fatalf("run status = %q, want failed", run.Status)
	}
	if run.Model != "fake-model" {
		t.Fatalf("run model = %q, want fake-model", run.Model)
	}

	errorsData, err := os.ReadFile(filepath.Join(runDir, "errors.jsonl"))
	if err != nil {
		t.Fatalf("read errors.jsonl: %v", err)
	}
	if !strings.Contains(string(errorsData), parseErr.Error()) {
		t.Fatalf("errors.jsonl missing parse error:\n%s", errorsData)
	}

	logData, err := os.ReadFile(p.Path(filepath.Join(project.LogsDir, "runs.jsonl")))
	if err != nil {
		t.Fatalf("read runs.jsonl: %v", err)
	}
	if !strings.Contains(string(logData), recorder.id()) || !strings.Contains(string(logData), parseErr.Error()) {
		t.Fatalf("runs.jsonl missing run id/error:\n%s", logData)
	}
}

func TestAskRunRecorderWritesNumberedModelCalls(t *testing.T) {
	p := &project.Project{Dir: t.TempDir()}
	recorder, err := newAskRunRecorder(p, askRunConfig{Question: "Summarize the story", Mode: "recall", MaxEvidence: 2})
	if err != nil {
		t.Fatalf("newAskRunRecorder: %v", err)
	}
	fake := &askRunFakeProvider{resp: provider.GenerationResponse{Content: `{"answer":"ok","evidence":[]}`}}
	wrapped := &askRecordingProvider{inner: fake, recorder: recorder}
	for _, content := range []string{"## Task\n\nCondense these evidence paragraphs for a later answer to the question.", "final answer call"} {
		_, err := wrapped.Generate(context.Background(), provider.GenerationRequest{
			Model:    "fake-model",
			Messages: []provider.Message{{Role: "user", Content: content}},
			JSONMode: true,
		})
		if err != nil {
			t.Fatalf("Generate %q: %v", content, err)
		}
	}

	runDir := recorder.runDir()
	for _, name := range []string{
		"calls/0001-request.json",
		"calls/0001-prompt.md",
		"calls/0001-raw-response.txt",
		"calls/0002-request.json",
		"calls/0002-prompt.md",
		"calls/0002-raw-response.txt",
	} {
		if _, err := os.Stat(filepath.Join(runDir, name)); err != nil {
			t.Fatalf("missing numbered call artifact %s: %v", name, err)
		}
	}
	rootPrompt, err := os.ReadFile(filepath.Join(runDir, "prompt.md"))
	if err != nil {
		t.Fatalf("read root prompt.md: %v", err)
	}
	if !strings.Contains(string(rootPrompt), "final answer call") || strings.Contains(string(rootPrompt), "Condense these evidence paragraphs") {
		t.Fatalf("root prompt should mirror latest call:\n%s", rootPrompt)
	}
	for _, item := range []struct{ file, stage string }{
		{"calls/0001-request.json", "condense"},
		{"calls/0001-raw-response.meta.json", "condense"},
		{"calls/0002-request.json", "discussion"},
		{"calls/0002-raw-response.meta.json", "discussion"},
	} {
		data, err := os.ReadFile(filepath.Join(runDir, item.file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), `"stage": "`+item.stage+`"`) {
			t.Fatalf("%s missing stage %s: %s", item.file, item.stage, data)
		}
	}
}

func TestAskRunRecorderAuditsDecisionAndDiscussionSequence(t *testing.T) {
	p := &project.Project{Dir: t.TempDir()}
	recorder, err := newAskRunRecorder(p, askRunConfig{Question: "Is Mara there?", Mode: "recall"})
	if err != nil {
		t.Fatal(err)
	}
	if err := recorder.setDecisionModel("laya:en"); err != nil {
		t.Fatal(err)
	}
	decider := &askRecordingDecider{inner: &askRunFakeDecider{resp: decision.Response{
		Model: "laya:en", Answers: map[string]decision.Answer{query.TriageTemplateVersion: {
			Type: "choice", Choice: "bounded", Confidence: .9,
			Probabilities: map[string]float64{"bounded": .9, "open_ended": .08, "uncertain": .02},
		}}, Usage: decision.Usage{InputTokens: 14, OutputTokens: 4}, DoneReason: "decide",
	}}, recorder: recorder}
	_, err = decider.Decide(context.Background(), decision.Request{
		Model: "laya:en", State: map[string]string{"question": "Is Mara there?"},
		Questions: map[string]decision.Question{query.TriageTemplateVersion: {Type: "choice"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	prov := &askRecordingProvider{inner: &askRunFakeProvider{resp: provider.GenerationResponse{Content: "{}"}}, recorder: recorder}
	_, err = prov.Generate(context.Background(), provider.GenerationRequest{Model: "discussion-model", Messages: []provider.Message{{Role: "user", Content: "context"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := recorder.setModel("discussion-model"); err != nil {
		t.Fatal(err)
	}
	if err := recorder.recordRoute("discussion", "bounded_probability_below_threshold"); err != nil {
		t.Fatal(err)
	}
	if err := recorder.finish(nil, "ask-v1"); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"calls/0001-request.json", "calls/0001-response.json", "calls/0001-response.meta.json", "calls/0002-request.json", "calls/0002-raw-response.meta.json"} {
		if _, err := os.Stat(filepath.Join(recorder.runDir(), name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	decisionMeta, err := os.ReadFile(filepath.Join(recorder.runDir(), "calls", "0001-response.meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"confidence": 0.9`, `"bounded": 0.9`, `"input_tokens": 14`, `"stage": "triage"`} {
		if !strings.Contains(string(decisionMeta), want) {
			t.Fatalf("decision audit missing %s: %s", want, decisionMeta)
		}
	}
	runData, err := os.ReadFile(filepath.Join(recorder.runDir(), "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var run askRunRecord
	if err := json.Unmarshal(runData, &run); err != nil {
		t.Fatal(err)
	}
	if run.Route != "discussion" || run.Model != "discussion-model" || run.DecisionModel != "laya:en" || run.FallbackReason != "bounded_probability_below_threshold" {
		t.Fatalf("incorrect run routing audit: %+v", run)
	}
}

func TestAskRunRecorderAuditsTruncatedDecisionAndFailedRun(t *testing.T) {
	p := &project.Project{Dir: t.TempDir()}
	recorder, err := newAskRunRecorder(p, askRunConfig{Question: "Did she leave?"})
	if err != nil {
		t.Fatal(err)
	}
	truncated := errors.New("decision state truncated")
	decider := &askRecordingDecider{inner: &askRunFakeDecider{
		resp: decision.Response{Model: "laya:en", StateTruncated: true}, err: truncated,
	}, recorder: recorder}
	_, err = decider.Decide(context.Background(), decision.Request{
		Model: "laya:en", Questions: map[string]decision.Question{query.TriageTemplateVersion: {Type: "choice"}},
	})
	if !errors.Is(err, truncated) {
		t.Fatalf("decision error = %v", err)
	}
	if err := recorder.recordRoute("discussion", "triage_truncated"); err != nil {
		t.Fatal(err)
	}
	if err := recorder.finish(errors.New("discussion provider unavailable"), ""); err != nil {
		t.Fatal(err)
	}
	meta, err := os.ReadFile(filepath.Join(recorder.runDir(), "calls", "0001-response.meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"state_truncated": true`, `"provider_error": "decision state truncated"`} {
		if !strings.Contains(string(meta), want) {
			t.Fatalf("decision metadata missing %s: %s", want, meta)
		}
	}
	runData, err := os.ReadFile(filepath.Join(recorder.runDir(), "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var run askRunRecord
	if err := json.Unmarshal(runData, &run); err != nil {
		t.Fatal(err)
	}
	if run.Status != askRunStatusFailed || run.FallbackReason != "triage_truncated" {
		t.Fatalf("incorrect failed run audit: %+v", run)
	}
}

func TestAskRunRecorderMirrorsLatestBoundedDecision(t *testing.T) {
	p := &project.Project{Dir: t.TempDir()}
	recorder, err := newAskRunRecorder(p, askRunConfig{Question: "Is Mara there?"})
	if err != nil {
		t.Fatal(err)
	}
	decider := &askRecordingDecider{inner: &askRunFakeDecider{resp: decision.Response{
		Model: "laya:en", DoneReason: "decide", Answers: map[string]decision.Answer{
			query.BoundedTemplateVersion: {Type: "choice", Choice: "yes", Confidence: .95, Probabilities: map[string]float64{"yes": .95, "no": .02, "unknown": .03}},
		},
	}}, recorder: recorder}
	_, err = decider.Decide(context.Background(), decision.Request{
		Model: "laya:en", State: map[string]string{"context": "Mara is in the room."},
		Questions: map[string]decision.Question{query.BoundedTemplateVersion: {Type: "choice"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := os.ReadFile(filepath.Join(recorder.runDir(), "prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prompt), "Mara is in the room") || !strings.Contains(string(prompt), "bounded_answer") {
		t.Fatalf("incorrect decision prompt mirror: %s", prompt)
	}
	raw, err := os.ReadFile(filepath.Join(recorder.runDir(), "raw-response.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"choice": "yes"`) {
		t.Fatalf("incorrect decision response mirror: %s", raw)
	}
}
