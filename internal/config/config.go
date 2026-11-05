// Package config defines the story.toml project configuration schema.
package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// FileName is the name of the project configuration file.
const FileName = "story.toml"

const (
	// DefaultSceneCardWorkers is the bounded default for scene-card extraction
	// in newly created projects.
	DefaultSceneCardWorkers = 4
	legacySceneCardWorkers  = 1
)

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

// DecisionConfig configures the separate Ollaya decision service.
// Existing projects must add this section before running a new compile.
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

// SelectedModel chooses the explicit checkpoint for the project language.
// Ollaya's router cannot reliably identify language from short evidence states.
func (c DecisionConfig) SelectedModel(language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	if language == "en" || strings.HasPrefix(language, "en-") || strings.HasPrefix(language, "en_") {
		return strings.TrimSpace(c.EnglishModel)
	}
	return strings.TrimSpace(c.MultilingualModel)
}

// Validate checks the decision settings required by compilation.
func (c DecisionConfig) Validate() error {
	if strings.TrimSpace(c.BaseURL) == "" {
		return fmt.Errorf("decision.base_url is required; add [decision] to story.toml")
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("decision.base_url must be an HTTP(S) server URL")
	}
	if strings.TrimSpace(c.EnglishModel) == "" || strings.TrimSpace(c.MultilingualModel) == "" {
		return fmt.Errorf("decision.english_model and decision.multilingual_model are required")
	}
	if c.RequestTimeoutSeconds < 0 {
		return fmt.Errorf("decision.request_timeout_seconds must be non-negative")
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
		// Retained in memory for legacy readers. Version 2 serialization writes
		// only deterministic task policy, so these never become provider setup.
		Compile: CompileConfig{
			TargetContextTokens:     12000,
			WindowOverlapParagraphs: 3,
			SceneDetection:          "hybrid",
			SceneCardFailurePolicy:  "retry-fallback",
			SceneCardWorkers:        DefaultSceneCardWorkers,
			Verification:            true,
			VerificationMode:        "selective",
		},
		// Compatibility-only in-memory defaults for v0.1 readers. Save omits
		// them from v0.2 projects and the v0.2 command paths never activate them.
		LLM: LLMConfig{DefaultProvider: "local", Providers: map[string]LLMProviderConfig{
			"local": {Type: "openai-compatible", BaseURL: "http://127.0.0.1:11434/v1", RequestTimeoutSeconds: 300},
		}, Roles: map[string]LLMRoleConfig{
			"extraction":   {Provider: "local", PromptProfile: "conservative"},
			"verification": {Provider: "local", PromptProfile: "strict-evidence"},
			"discussion":   {Provider: "local", PromptProfile: "literary-analysis"},
		}},
		Decision: DecisionConfig{BaseURL: "http://127.0.0.1:11435", EnglishModel: "laya:en", MultilingualModel: "laya:multilingual", RequestTimeoutSeconds: 60},
		Ask:      AskConfig{ContextWindowTokens: DefaultAskContextWindowTokens, OutputReserveTokens: DefaultAskOutputReserveTokens},
		Task:     TaskConfig{EvidenceLimitBytes: 96 * 1024, SubmissionLimitBytes: 256 * 1024},
	}
}

// Load reads story.toml from the given project directory.
func Load(projectDir string) (Config, error) {
	var cfg Config
	path := filepath.Join(projectDir, FileName)
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return Config{}, fmt.Errorf("load %s: %w", path, err)
	}
	if cfg.Version != 1 && cfg.Version != 2 {
		return Config{}, fmt.Errorf("load %s: unsupported config version %d", path, cfg.Version)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("load %s: %w", path, err)
	}
	return cfg, nil
}

// Validate checks configuration values that affect bounded compilation.
func (c Config) Validate() error {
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

// EffectiveSceneCardWorkers returns the configured scene-card worker count,
// applying the legacy serial limit for configurations that omit the field.
func (c CompileConfig) EffectiveSceneCardWorkers() (int, error) {
	if c.SceneCardWorkers < 0 {
		return 0, fmt.Errorf("compile.scene_card_workers must be non-negative, got %d", c.SceneCardWorkers)
	}
	if c.SceneCardWorkers == 0 {
		return legacySceneCardWorkers, nil
	}
	return c.SceneCardWorkers, nil
}

// Save writes the configuration atomically to story.toml in projectDir.
func Save(projectDir string, cfg Config) error {
	path := filepath.Join(projectDir, FileName)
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
