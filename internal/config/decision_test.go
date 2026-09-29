package config

import (
	"strings"
	"testing"
)

func TestDefaultDecisionConfig(t *testing.T) {
	cfg := Default("id", "Novel", "en")
	if err := cfg.Decision.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Decision.BaseURL != "http://127.0.0.1:11435" || cfg.Decision.SelectedModel("en-GB") != "laya:en" || cfg.Decision.SelectedModel("sl") != "laya:multilingual" {
		t.Fatalf("default decision config = %+v", cfg.Decision)
	}
}

func TestMissingDecisionConfigRequiresMigrationAtCompile(t *testing.T) {
	if err := (DecisionConfig{}).Validate(); err == nil || !strings.Contains(err.Error(), "[decision]") {
		t.Fatalf("error = %v", err)
	}
}
