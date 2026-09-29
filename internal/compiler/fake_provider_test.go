package compiler_test

import (
	"context"
	"sync"
	"time"

	"github.com/nusapuksic/story/internal/provider"
)

// fakeProvider implements provider.Provider using a fixed response string.
type fakeProvider struct {
	mu            sync.Mutex
	response      string
	responses     []string
	finishReason  string
	promptTokens  int
	outputTokens  int
	err           error
	errors        []error
	requests      []provider.GenerationRequest
	responseFunc  func(provider.GenerationRequest, int) string
	generateDelay time.Duration
	active        int
	maxActive     int
}

func (f *fakeProvider) Health(_ context.Context) error { return f.err }
func (f *fakeProvider) Models(_ context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "fake-model"}}, f.err
}
func (f *fakeProvider) Capabilities(_ context.Context, _ string) (provider.Capabilities, error) {
	return provider.Capabilities{Chat: true, JSONMode: true}, f.err
}
func (f *fakeProvider) Generate(_ context.Context, req provider.GenerationRequest) (provider.GenerationResponse, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	idx := len(f.requests) - 1
	response := f.response
	responses := append([]string(nil), f.responses...)
	responseFunc := f.responseFunc
	err := f.err
	errs := append([]error(nil), f.errors...)
	f.active++
	if f.active > f.maxActive {
		f.maxActive = f.active
	}
	delay := f.generateDelay
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
	}()

	if delay > 0 {
		time.Sleep(delay)
	}

	content := response
	if responseFunc != nil {
		content = responseFunc(req, idx)
	} else if len(responses) > 0 {
		responseIdx := idx
		if responseIdx >= len(responses) {
			responseIdx = len(responses) - 1
		}
		content = responses[responseIdx]
	}

	if len(errs) > 0 {
		errIdx := idx
		if errIdx >= len(errs) {
			errIdx = len(errs) - 1
		}
		err = errs[errIdx]
	}

	return provider.GenerationResponse{
		Content:      content,
		FinishReason: f.finishReason,
		PromptTokens: f.promptTokens,
		OutputTokens: f.outputTokens,
	}, err
}

func (f *fakeProvider) maxGenerateConcurrency() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.maxActive
}
func (f *fakeProvider) Embed(_ context.Context, _ provider.EmbeddingRequest) (provider.EmbeddingResponse, error) {
	return provider.EmbeddingResponse{}, f.err
}
