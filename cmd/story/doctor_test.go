package main

import (
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/config"
)

func TestValidateConfigUsesVersionAwarePolicy(t *testing.T) {
	cfg := config.Default("id", "Novel", "en")
	cfg.LLM.Providers = map[string]config.LLMProviderConfig{"historical": {Type: "retired-provider", BaseURL: ""}}
	cfg.Decision = config.DecisionConfig{BaseURL: "not a URL", RequestTimeoutSeconds: -1}
	cfg.Ask.ContextWindowTokens = -1
	cfg.Compile.SceneCardWorkers = -1
	if err := validateConfig(cfg); err != nil {
		t.Fatalf("v2 activated historical inference settings: %v", err)
	}
	cfg.Task.SubmissionLimitBytes = 256*1024 + 1
	if err := validateConfig(cfg); err == nil || !strings.Contains(err.Error(), "submission_limit_bytes") {
		t.Fatalf("v2 task policy was not validated: %v", err)
	}
	cfg = config.Default("id", "Novel", "en")
	cfg.Version = 3
	if err := validateConfig(cfg); err == nil || !strings.Contains(err.Error(), "unsupported config version") {
		t.Fatalf("unsupported format accepted: %v", err)
	}
	cfg.Version = 2
	cfg.ProjectID = "   "
	if err := validateConfig(cfg); err == nil || !strings.Contains(err.Error(), "project_id") {
		t.Fatalf("missing identity accepted: %v", err)
	}
}
