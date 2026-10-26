package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultSceneCardWorkers(t *testing.T) {
	cfg := Default("project-id", "Novel", "en")
	if cfg.Compile.SceneCardWorkers != DefaultSceneCardWorkers {
		t.Fatalf("SceneCardWorkers = %d, want %d", cfg.Compile.SceneCardWorkers, DefaultSceneCardWorkers)
	}
	if workers, err := cfg.Compile.EffectiveSceneCardWorkers(); err != nil || workers != DefaultSceneCardWorkers {
		t.Fatalf("EffectiveSceneCardWorkers = %d, %v; want %d, nil", workers, err, DefaultSceneCardWorkers)
	}
}

func TestDefaultVerificationMode(t *testing.T) {
	cfg := Default("project-id", "Novel", "en")
	if cfg.Compile.VerificationMode != "selective" {
		t.Fatalf("VerificationMode = %q, want selective", cfg.Compile.VerificationMode)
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

func TestEffectiveSceneCardWorkersTreatsZeroAsDefault(t *testing.T) {
	workers, err := (CompileConfig{}).EffectiveSceneCardWorkers()
	if err != nil {
		t.Fatalf("EffectiveSceneCardWorkers: %v", err)
	}
	if workers != 1 {
		t.Fatalf("workers = %d, want 1 for legacy zero value", workers)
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
