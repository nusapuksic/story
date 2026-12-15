// Package config defines the story.toml project configuration schema.
package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/nusapuksic/story/internal/pathpolicy"
)

// FileName is the name of the project configuration file.
const FileName = "story.toml"

// Config is the root project configuration stored in story.toml.
type Config struct {
	Version    int              `toml:"version"`
	ProjectID  string           `toml:"project_id"`
	Title      string           `toml:"title"`
	Language   string           `toml:"language"`
	Manuscript ManuscriptConfig `toml:"manuscript"`
	Compile    CompileConfig    `toml:"compile"`
	LLM        LLMConfig        `toml:"llm"`
	Decision   DecisionConfig   `toml:"decision"`
	Ask        AskConfig        `toml:"ask"`
	Embeddings EmbeddingsConfig `toml:"embeddings"`
	// Task is the provider-independent policy used by v0.2 host-agent work.
	// The legacy inference sections above stay readable for v0.1 projects but
	// are intentionally never emitted for new projects.
	Task TaskConfig `toml:"task"`
}

// TaskConfig controls bounded host-agent task preparation without identifying
// or configuring the host's model.
type TaskConfig struct {
	EvidenceLimitBytes   int `toml:"evidence_limit_bytes"`
	SubmissionLimitBytes int `toml:"submission_limit_bytes"`
}

// ManuscriptConfig configures canonical manuscript handling.
type ManuscriptConfig struct {
	CanonicalFormat   string   `toml:"canonical_format"`
	ChapterBoundary   string   `toml:"chapter_boundary"`
	SceneBreakMarkers []string `toml:"scene_break_markers"`
}

// CompileConfig controls compilation pipeline behaviour.
type CompileConfig struct {
	TargetContextTokens int `toml:"target_context_tokens"`
	// MaximumOutputTokens caps generated output tokens; zero leaves the provider default unchanged.
	MaximumOutputTokens     int    `toml:"maximum_output_tokens"`
	WindowOverlapParagraphs int    `toml:"window_overlap_paragraphs"`
	SceneDetection          string `toml:"scene_detection"`
	// SceneTargetCount requests roughly even deterministic fallback scenes when scene detection finds no boundaries.
	SceneTargetCount int `toml:"scene_target_count"`
	// SceneMaxParagraphs is a legacy deterministic fallback cap; chunks are balanced to avoid tiny tails.
	SceneMaxParagraphs     int    `toml:"scene_max_paragraphs"`
	SceneCardFailurePolicy string `toml:"scene_card_failure_policy"`
	// SceneCardWorkers bounds concurrent scene-card provider calls. Zero uses
	// the legacy serial limit for compatibility with older configurations.
	SceneCardWorkers   int     `toml:"scene_card_workers"`
	Verification       bool    `toml:"verification"`
	VerificationMode   string  `toml:"verification_mode"`
	AutoAcceptVerified bool    `toml:"auto_accept_verified"`
	Temperature        float64 `toml:"temperature"`
}

// LLMProviderConfig configures one LLM provider endpoint.
type LLMProviderConfig struct {
	Type                  string `toml:"type"`
	BaseURL               string `toml:"base_url"`
	APIKeyEnv             string `toml:"api_key_env"`
	RequestTimeoutSeconds int    `toml:"request_timeout_seconds"`
}

// LLMRoleConfig configures one model role (extraction, verification, discussion).
type LLMRoleConfig struct {
	Provider      string `toml:"provider"`
	Model         string `toml:"model"`
	PromptProfile string `toml:"prompt_profile"`
}

// LLMConfig holds all LLM provider and role configuration.
type LLMConfig struct {
	DefaultProvider string                       `toml:"default_provider"`
	Providers       map[string]LLMProviderConfig `toml:"providers"`
	Roles           map[string]LLMRoleConfig     `toml:"roles"`
}

// DecisionConfig retains historical Ollaya provenance. Story never activates it.
type DecisionConfig struct {
	BaseURL               string `toml:"base_url"`
	APIKeyEnv             string `toml:"api_key_env"`
	EnglishModel          string `toml:"english_model"`
	MultilingualModel     string `toml:"multilingual_model"`
	RequestTimeoutSeconds int    `toml:"request_timeout_seconds"`
}

// AskConfig bounds discussion prompts separately from compile windows.
type AskConfig struct {
	ContextWindowTokens int `toml:"context_window_tokens"`
	OutputReserveTokens int `toml:"output_reserve_tokens"`
}

const (
	DefaultAskContextWindowTokens = 4096
	DefaultAskOutputReserveTokens = 768
)

func (c AskConfig) EffectiveContextWindowTokens() int {
	if c.ContextWindowTokens == 0 {
		return DefaultAskContextWindowTokens
	}
	return c.ContextWindowTokens
}

func (c AskConfig) EffectiveOutputReserveTokens() int {
	if c.OutputReserveTokens == 0 {
		return DefaultAskOutputReserveTokens
	}
	return c.OutputReserveTokens
}

func (c AskConfig) Validate() error {
	if c.ContextWindowTokens < 0 || c.OutputReserveTokens < 0 {
		return fmt.Errorf("ask context window and output reserve must be positive or omitted")
	}
	if c.EffectiveContextWindowTokens() < 1024 {
		return fmt.Errorf("ask.context_window_tokens must be at least 1024")
	}
	if c.EffectiveOutputReserveTokens() < 128 || c.EffectiveOutputReserveTokens() >= c.EffectiveContextWindowTokens()/2 {
		return fmt.Errorf("ask.output_reserve_tokens must be at least 128 and less than half the context window")
	}
	return nil
}

// EmbeddingsConfig configures optional embedding generation.
type EmbeddingsConfig struct {
	Enabled  bool   `toml:"enabled"`
	Provider string `toml:"provider"`
	Model    string `toml:"model"`
}

// Default returns the default configuration for a new project.
func Default(projectID, title, language string) Config {
	return Config{
		Version:   2,
		ProjectID: projectID,
		Title:     title,
		Language:  language,
		Manuscript: ManuscriptConfig{
			CanonicalFormat:   "markdown",
			ChapterBoundary:   "hard",
			SceneBreakMarkers: []string{"***", "* * *", "---", "§"},
		},
		Task: TaskConfig{EvidenceLimitBytes: 96 * 1024, SubmissionLimitBytes: 256 * 1024},
	}
}

// Load reads story.toml from the given project directory.
func Load(projectDir string) (Config, error) {
	var cfg Config
	path, err := pathpolicy.Resolve(projectDir, FileName)
	if err != nil {
		return Config{}, err
	}
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return Config{}, fmt.Errorf("load %s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("load %s: %w", path, err)
	}
	return cfg, nil
}

// Validate checks project identity and the policy belonging to its format.
// Version 2 inference fields are historical data, not active configuration.
func (c Config) Validate() error {
	if c.Version != 1 && c.Version != 2 {
		return fmt.Errorf("unsupported config version %d", c.Version)
	}
	if strings.TrimSpace(c.ProjectID) == "" {
		return fmt.Errorf("project_id is required")
	}
	if c.Version == 2 {
		if c.Task.EvidenceLimitBytes < 0 {
			return fmt.Errorf("task.evidence_limit_bytes must be non-negative")
		}
		if c.Task.SubmissionLimitBytes < 0 || c.Task.SubmissionLimitBytes > 256*1024 {
			return fmt.Errorf("task.submission_limit_bytes must be between 0 and 262144 (0 uses the default)")
		}
		return nil
	}
	if err := c.Ask.Validate(); err != nil {
		return err
	}
	if c.Compile.SceneCardWorkers < 0 {
		return fmt.Errorf("compile.scene_card_workers must be non-negative, got %d", c.Compile.SceneCardWorkers)
	}
	return nil
}

// Save writes the configuration atomically to story.toml in projectDir.
func Save(projectDir string, cfg Config) error {
	path, err := pathpolicy.Resolve(projectDir, FileName)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(projectDir, ".story.toml.*")
	if err != nil {
		return fmt.Errorf("save %s: %w", path, err)
	}
	defer os.Remove(tmp.Name())
	value := any(cfg)
	if cfg.Version == 2 {
		// Do not leak a localhost provider, model name, credential variable, or
		// inference tuning into newly initialized host-agent projects.
		value = struct {
			Version    int              `toml:"version"`
			ProjectID  string           `toml:"project_id"`
			Title      string           `toml:"title"`
			Language   string           `toml:"language"`
			Manuscript ManuscriptConfig `toml:"manuscript"`
			Task       TaskConfig       `toml:"task"`
		}{cfg.Version, cfg.ProjectID, cfg.Title, cfg.Language, cfg.Manuscript, cfg.Task}
	}
	if err := toml.NewEncoder(tmp).Encode(value); err != nil {
		tmp.Close()
		return fmt.Errorf("save %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("save %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("save %s: %w", path, err)
	}
	return nil
}
