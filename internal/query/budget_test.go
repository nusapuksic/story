package query

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/provider"
	"github.com/nusapuksic/story/internal/store"
)

type scriptedBudgetProvider struct {
	provider.Provider
	responses []provider.GenerationResponse
	requests  []provider.GenerationRequest
}

func (p *scriptedBudgetProvider) Generate(_ context.Context, req provider.GenerationRequest) (provider.GenerationResponse, error) {
	p.requests = append(p.requests, req)
	if len(p.responses) == 0 {
		return provider.GenerationResponse{}, errors.New("unexpected call")
	}
	resp := p.responses[0]
	p.responses = p.responses[1:]
	return resp, nil
}

func TestBudgetDiscussionPacketPrunesToOutputHeadroom(t *testing.T) {
	packet := evidencePacket{Paragraphs: []store.ParagraphRow{
		{ID: "p-1", Text: "first evidence " + strings.Repeat("a", 400)},
		{ID: "p-2", Text: "later evidence " + strings.Repeat("b", 4000)},
	}}
	packed, userPrompt, err := budgetDiscussionPacket("system", "What happened?", "recall", packet, 1024, 256)
	if err != nil {
		t.Fatal(err)
	}
	if len(packed.Paragraphs) != 1 || packed.Paragraphs[0].ID != "p-1" {
		t.Fatalf("wrong paragraphs: %+v", packed.Paragraphs)
	}
	if !promptFits([]provider.Message{{Role: "system", Content: "system"}, {Role: "user", Content: userPrompt}}, 1024, 256) {
		t.Fatal("packet exceeded budget")
	}
	if len(packet.Paragraphs) != 2 {
		t.Fatal("mutated original packet")
	}
}

func TestEndingBudgetPrunesEarlierParagraphFirst(t *testing.T) {
	packet := evidencePacket{Intent: intentEnding, Paragraphs: []store.ParagraphRow{
		{ID: "p-earlier", Text: strings.Repeat("x", 4000)},
		{ID: "p-final", Text: "The lake covers the village."},
	}}
	packed, _, err := budgetDiscussionPacket("system", "How does the story end?", "recall", packet, 1024, 256)
	if err != nil {
		t.Fatal(err)
	}
	if len(packed.Paragraphs) != 1 || packed.Paragraphs[0].ID != "p-final" {
		t.Fatalf("ending evidence was pruned: %+v", packed.Paragraphs)
	}
}

func TestBudgetDiscussionPacketFailsWhenRequiredEvidenceCannotFit(t *testing.T) {
	packet := evidencePacket{Paragraphs: []store.ParagraphRow{{ID: "p-1", Text: strings.Repeat("x", 5000)}}}
	_, _, err := budgetDiscussionPacket("system", "question", "recall", packet, 1024, 256)
	if !errors.Is(err, ErrInsufficientContext) {
		t.Fatalf("error = %v", err)
	}
}

func TestRecordedFourKPromptExceedsDefaultPromptAllowance(t *testing.T) {
	// The recorded cutoff request had 1,183 system bytes, 9,933 user bytes,
	// 4,076 prompt tokens, and only 20 output tokens in a 4,096 window.
	messages := []provider.Message{{Role: "system", Content: strings.Repeat("s", 1183)}, {Role: "user", Content: strings.Repeat("u", 9933)}}
	if got := estimatedPromptTokens(messages); got != 5606 {
		t.Fatalf("estimate = %d", got)
	}
	if promptFits(messages, 4096, 768) {
		t.Fatal("recorded-size prompt passed 4K budget")
	}
}

func TestBudgetKeepsCompactRoleWhenParagraphIsTooLong(t *testing.T) {
	packet := evidencePacket{
		CharacterRoles: []CharacterRoleContext{{CharacterID: "c-1", CanonicalName: "Mira", Classification: "principal"}},
		Paragraphs:     []store.ParagraphRow{{ID: "p-1", Text: strings.Repeat("x", 6000)}},
	}
	packed, _, err := budgetDiscussionPacket("system", "Who is the main character?", "recall", packet, 1024, 256)
	if err != nil {
		t.Fatal(err)
	}
	if len(packed.CharacterRoles) != 1 || len(packed.Paragraphs) != 0 {
		t.Fatalf("wrong packet: %+v", packed)
	}
}

func TestExecuteDiscussionRetriesLengthWithSmallerPrompt(t *testing.T) {
	p := &scriptedBudgetProvider{responses: []provider.GenerationResponse{
		{Content: `{"answer":"cut"}`, FinishReason: "length", PromptTokens: 2800, OutputTokens: 20},
		{Content: `{"answer":"complete","uncertainties":[]}`, FinishReason: "stop"},
	}}
	packet := evidencePacket{Paragraphs: []store.ParagraphRow{
		{ID: "p-1", Text: strings.Repeat("a", 400)},
		{ID: "p-2", Text: strings.Repeat("b", 2000)},
	}}
	answer, err := executeDiscussion(context.Background(), p, "test", "What happened?", Options{Mode: "recall"}, packet)
	if err != nil {
		t.Fatal(err)
	}
	if answer.Answer != "complete" {
		t.Fatalf("answer = %q", answer.Answer)
	}
	if len(p.requests) != 2 {
		t.Fatalf("calls = %d", len(p.requests))
	}
	if len(p.requests[1].Messages[1].Content) >= len(p.requests[0].Messages[1].Content) {
		t.Fatal("retry did not shrink prompt")
	}
	for _, req := range p.requests {
		if req.MaxTokens != 768 {
			t.Fatalf("max tokens = %d", req.MaxTokens)
		}
	}
}

func TestExecuteDiscussionRejectsSecondLength(t *testing.T) {
	p := &scriptedBudgetProvider{responses: []provider.GenerationResponse{
		{Content: `{"answer":"cut"}`, FinishReason: "length"},
		{Content: `{"answer":"still cut"}`, FinishReason: "length"},
	}}
	packet := evidencePacket{Paragraphs: []store.ParagraphRow{
		{ID: "p-1", Text: strings.Repeat("a", 300)},
		{ID: "p-2", Text: strings.Repeat("b", 1500)},
	}}
	_, err := executeDiscussion(context.Background(), p, "test", "What happened?", Options{Mode: "recall"}, packet)
	if err == nil || !strings.Contains(err.Error(), "truncated twice") {
		t.Fatalf("error = %v", err)
	}
}

func TestCondenseRejectsTruncatedDigest(t *testing.T) {
	p := &scriptedBudgetProvider{responses: []provider.GenerationResponse{
		{Content: `{"summary":"incomplete"}`, FinishReason: "length"},
	}}
	_, err := condenseParagraphEvidence(context.Background(), p, "test", "What happened?", Options{Mode: "recall", MaxEvidence: 1}, []store.ParagraphRow{{ID: "p-1", Text: "Short evidence."}})
	if err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("error = %v", err)
	}
}
