package query

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nusapuksic/story/internal/ids"
	storyprompts "github.com/nusapuksic/story/internal/prompts"
	"github.com/nusapuksic/story/internal/provider"
)

// ErrInsufficientContext means even the smallest useful packet cannot leave
// output headroom in the configured ask window.
var ErrInsufficientContext = errors.New("ask evidence exceeds the configured context window; increase ask.context_window_tokens or narrow the question")

const promptTokenSafetyBytes = 2 // conservative estimate across tokenizers

func askWindow(opts Options) int {
	if opts.AskContextWindowTokens > 0 {
		return opts.AskContextWindowTokens
	}
	return 4096
}

func askReserve(opts Options) int {
	if opts.AskOutputReserveTokens > 0 {
		return opts.AskOutputReserveTokens
	}
	return 768
}

func estimatedPromptTokens(messages []provider.Message) int {
	bytes := 0
	for _, message := range messages {
		bytes += len([]byte(message.Content)) + 16
	}
	return (bytes+promptTokenSafetyBytes-1)/promptTokenSafetyBytes + 32
}

func promptFits(messages []provider.Message, window, reserve int) bool {
	return estimatedPromptTokens(messages)+reserve <= window
}

func packetHasEvidence(packet evidencePacket) bool {
	return len(packet.Paragraphs)+len(packet.SceneCards)+len(packet.Digests)+len(packet.Summaries)+len(packet.CharacterRoles)+len(packet.EntityContext) > 0
}

// removeLowestPriorityContext prunes whole records, never partial source text.
// Retrieval order ranks items within each section, so later items go first.
func removeLowestPriorityContext(packet *evidencePacket) bool {
	if len(packet.SceneCards) > 0 {
		if packet.Intent != intentEnding || len(packet.SceneCards) > 1 {
			if packet.Intent == intentEnding {
				// Ending cards are chronological; preserve the final scene.
				packet.SceneCards = packet.SceneCards[1:]
			} else {
				packet.SceneCards = packet.SceneCards[:len(packet.SceneCards)-1]
			}
			return true
		}
	}
	if len(packet.Paragraphs) > 1 {
		if packet.Intent == intentEnding {
			packet.Paragraphs = packet.Paragraphs[1:]
		} else {
			packet.Paragraphs = packet.Paragraphs[:len(packet.Paragraphs)-1]
		}
		return true
	}
	if len(packet.EntityContext) > 0 {
		packet.EntityContext = packet.EntityContext[:len(packet.EntityContext)-1]
		return true
	}
	if len(packet.Digests) > 0 {
		packet.Digests = packet.Digests[:len(packet.Digests)-1]
		return true
	}
	if len(packet.Paragraphs) == 1 && len(packet.Summaries)+len(packet.CharacterRoles) > 0 {
		// A very long paragraph must not crowd out a concise compiled record.
		packet.Paragraphs = nil
		return true
	}
	if len(packet.Summaries) > 0 {
		packet.Summaries = packet.Summaries[:len(packet.Summaries)-1]
		return true
	}
	if len(packet.CharacterRoles) > 0 {
		packet.CharacterRoles = packet.CharacterRoles[:len(packet.CharacterRoles)-1]
		return true
	}
	if len(packet.Paragraphs) > 0 {
		packet.Paragraphs = packet.Paragraphs[:len(packet.Paragraphs)-1]
		return true
	}
	if len(packet.SceneCards) > 0 {
		packet.SceneCards = packet.SceneCards[:len(packet.SceneCards)-1]
		return true
	}
	return false
}

func budgetDiscussionPacket(systemPrompt, question, mode string, packet evidencePacket, window, reserve int) (evidencePacket, string, error) {
	for packetHasEvidence(packet) {
		userPrompt := buildUserPrompt(question, mode, packet)
		messages := []provider.Message{{Role: "system", Content: systemPrompt}, {Role: "user", Content: userPrompt}}
		if promptFits(messages, window, reserve) {
			return packet, userPrompt, nil
		}
		if !removeLowestPriorityContext(&packet) {
			break
		}
	}
	return evidencePacket{}, "", ErrInsufficientContext
}

func executeDiscussion(ctx context.Context, prov provider.Provider, model, question string, opts Options, packet evidencePacket) (*Answer, error) {
	if prov == nil {
		return nil, errors.New("discussion model is unavailable")
	}
	loadedPrompt, err := storyprompts.Load(opts.PromptsDir, storyprompts.AnswerQuestion)
	if err != nil {
		fallback, _ := storyprompts.Default(storyprompts.AnswerQuestion)
		loadedPrompt = fallback
	}
	systemPrompt := buildSystemPrompt(loadedPrompt.Content, opts.Mode)
	window, reserve := askWindow(opts), askReserve(opts)
	if reserve < 128 || reserve >= window/2 {
		return nil, fmt.Errorf("invalid ask output reserve %d for context window %d", reserve, window)
	}
	queryRunID := strings.TrimSpace(opts.QueryRunID)
	if queryRunID == "" {
		queryRunID = ids.NewQueryRunID()
	}
	for attempt := 0; attempt < 2; attempt++ {
		_, userPrompt, err := budgetDiscussionPacket(systemPrompt, question, opts.Mode, packet, window, reserve)
		if err != nil {
			return nil, err
		}
		req := provider.GenerationRequest{
			Model:       model,
			Messages:    []provider.Message{{Role: "system", Content: systemPrompt}, {Role: "user", Content: userPrompt}},
			Temperature: 0.2, MaxTokens: reserve, JSONMode: true,
		}
		resp, err := prov.Generate(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("discussion model call: %w", err)
		}
		if strings.EqualFold(strings.TrimSpace(resp.FinishReason), "length") {
			if attempt == 1 {
				return nil, fmt.Errorf("discussion model response truncated twice (finish_reason=length); increase ask.context_window_tokens")
			}
			// Reported token use can expose a server window smaller than configured.
			// Reduce our window even when usage is missing, then re-pack from source.
			next := window * 3 / 4
			if resp.PromptTokens > 0 && resp.OutputTokens >= 0 {
				observed := resp.PromptTokens + resp.OutputTokens
				if observed < window {
					next = observed * 3 / 4
				}
			}
			if next >= window {
				next = window - 1
			}
			// A retry must actually remove context, even if the provider's token
			// accounting differs from our estimate.
			currentEstimate := estimatedPromptTokens(req.Messages) + reserve
			if next >= currentEstimate {
				next = currentEstimate - 1
			}
			window = next
			continue
		}
		raw, err := parseAnswerResponse(resp.Content)
		if err != nil {
			return nil, fmt.Errorf("parse model response: %w", err)
		}
		return &Answer{Answer: strings.TrimSpace(raw.Answer), Mode: opts.Mode, Uncertainties: raw.Uncertainties, QueryRunID: queryRunID, PromptVersion: loadedPrompt.Version}, nil
	}
	return nil, errors.New("discussion model did not complete")
}
