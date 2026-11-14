package config

import "testing"

func TestHistoricalDecisionConfigRemainsReadable(t *testing.T) {
	dir := t.TempDir()
	cfg := Default("id", "Novel", "en")
	cfg.Version = 1
	cfg.Decision = DecisionConfig{
		BaseURL:               "retired endpoint, not a URL",
		APIKeyEnv:             "OLD_STORY_KEY",
		EnglishModel:          "historical-en",
		MultilingualModel:     "historical-multilingual",
		RequestTimeoutSeconds: -1,
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("historical endpoint prevented project inspection: %v", err)
	}
	if loaded.Decision != cfg.Decision {
		t.Fatalf("historical decision provenance = %+v, want %+v", loaded.Decision, cfg.Decision)
	}
}
