package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDefaultHasNoInferenceConfiguration(t *testing.T) {
	cfg := Default("project-id", "Novel", "en")
	for name, value := range map[string]any{"compile": cfg.Compile, "llm": cfg.LLM, "decision": cfg.Decision, "ask": cfg.Ask, "embeddings": cfg.Embeddings} {
		if !reflect.ValueOf(value).IsZero() {
			t.Errorf("default %s contains inference settings: %+v", name, value)
		}
	}
	if cfg.Task.EvidenceLimitBytes != 96*1024 || cfg.Task.SubmissionLimitBytes != 256*1024 {
		t.Fatalf("default task policy = %+v", cfg.Task)
	}
}

func TestLoadRejectsNegativeSceneCardWorkers(t *testing.T) {
	dir := t.TempDir()
	data := `version = 1
project_id = "project-id"
title = "Novel"
language = "en"

[compile]
scene_card_workers = -1
`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Load(dir)
	if err == nil {
		t.Fatal("Load succeeded with negative scene_card_workers")
	}
	if !strings.Contains(err.Error(), "scene_card_workers must be non-negative") {
		t.Fatalf("Load error = %v, want scene_card_workers validation", err)
	}
}

func TestAskBudgetDefaultsAndValidation(t *testing.T) {
	legacy := AskConfig{}
	if legacy.EffectiveContextWindowTokens() != 4096 || legacy.EffectiveOutputReserveTokens() != 768 {
		t.Fatalf("legacy ask budget = %d/%d", legacy.EffectiveContextWindowTokens(), legacy.EffectiveOutputReserveTokens())
	}
	if err := legacy.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []AskConfig{
		{ContextWindowTokens: -1},
		{OutputReserveTokens: -1},
		{ContextWindowTokens: 1024, OutputReserveTokens: 600},
	} {
		if err := cfg.Validate(); err == nil {
			t.Fatalf("accepted invalid ask config: %+v", cfg)
		}
	}
}

func TestLoadV2PreservesButDoesNotValidateHistoricalInference(t *testing.T) {
	dir := t.TempDir()
	data := `version = 2
project_id = "project-id"
[llm.providers.old]
type = "retired-provider"
base_url = ""
[decision]
base_url = "invalid URL"
request_timeout_seconds = -1
[ask]
context_window_tokens = -1
[compile]
scene_card_workers = -1
[task]
evidence_limit_bytes = 1024
submission_limit_bytes = 2048
`
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("historical settings prevented v2 load: %v", err)
	}
	if cfg.LLM.Providers["old"].Type != "retired-provider" || cfg.Decision.BaseURL != "invalid URL" || cfg.Compile.SceneCardWorkers != -1 {
		t.Fatalf("load discarded historical provenance: %+v", cfg)
	}
	if err := os.WriteFile(path, []byte(data+"\n[invalid"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("malformed historical TOML accepted")
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(data, "submission_limit_bytes = 2048", "submission_limit_bytes = 262145")), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "submission_limit_bytes") {
		t.Fatalf("invalid task policy accepted: %v", err)
	}
}
