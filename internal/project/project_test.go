package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/config"
)

func TestMain(m *testing.M) {
	path := filepath.Join(os.TempDir(), "story-test-missing-env.toml")
	_ = os.Remove(path)
	_ = os.Setenv("STORY_ENV_CONFIG", path)
	os.Exit(m.Run())
}

func TestInitCreatesLayout(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "novel")
	p, err := Init(dir, InitOptions{Title: "My Novel", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Config.ProjectID == "" {
		t.Error("project_id not generated")
	}
	if p.Config.Title != "My Novel" {
		t.Errorf("title = %q", p.Config.Title)
	}
	for _, d := range []string{
		"story.toml",
		"story.sqlite",
		"source/original", "source/import-records",
		"manuscript/chapters",
		"model/scenes.jsonl", "reviews/decisions.jsonl",
		".story/cache", ".story/runs", ".story/locks", ".story/logs",
	} {
		if _, err := os.Stat(filepath.Join(dir, d)); err != nil {
			t.Errorf("missing %s: %v", d, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, PromptsDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("new project created inference prompts: %v", err)
	}

	got, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Config.ProjectID != p.Config.ProjectID {
		t.Errorf("reopened project_id = %q, want %q", got.Config.ProjectID, p.Config.ProjectID)
	}
}

func TestOpenPreservesHistoricalPromptFiles(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprintf("version-%d", version), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "novel")
			created, err := Init(dir, InitOptions{Title: "Prompted Novel"})
			if err != nil {
				t.Fatal(err)
			}
			created.Config.Version = version
			if err := config.Save(dir, created.Config); err != nil {
				t.Fatal(err)
			}

			promptPath := filepath.Join(dir, PromptsDir, "book-summary.md")
			if err := os.MkdirAll(filepath.Dir(promptPath), 0o755); err != nil {
				t.Fatal(err)
			}
			oldPrompt := "<!-- prompt_version: book-summary-v1 -->\n\nold local summary prompt\n"
			if err := os.WriteFile(promptPath, []byte(oldPrompt), 0o644); err != nil {
				t.Fatal(err)
			}

			opened, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			if opened.Config.ProjectID != created.Config.ProjectID {
				t.Errorf("project_id = %q, want %q", opened.Config.ProjectID, created.Config.ProjectID)
			}

			data, err := os.ReadFile(promptPath)
			if err != nil {
				t.Fatal(err)
			}
			content := string(data)
			if content != oldPrompt {
				t.Fatalf("open unexpectedly rewrote historical prompt:\n%s", content)
			}
			entries, err := os.ReadDir(filepath.Dir(promptPath))
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Fatalf("open created inference prompts: %+v", entries)
			}
		})
	}
}
func TestInitIsProviderFree(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "novel")
	_, err := Init(dir, InitOptions{Title: "My Novel"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "story.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"[llm]", "[decision]", "[ask]", "[embeddings]", "127.0.0.1"} {
		if strings.Contains(string(data), forbidden) {
			t.Errorf("provider configuration leaked into v2 story.toml: %s", forbidden)
		}
	}
}

func TestInitFailsOnNonemptyWithoutForce(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "existing.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(dir, InitOptions{}); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("err = %v, want ErrNotEmpty", err)
	}
	if _, err := Init(dir, InitOptions{Force: true}); err != nil {
		t.Fatalf("force init failed: %v", err)
	}
}

func TestOpenRejectsNonProject(t *testing.T) {
	if _, err := Open(t.TempDir()); !errors.Is(err, ErrInvalidProject) {
		t.Fatalf("err = %v, want ErrInvalidProject", err)
	}
}

func TestOpenOrInitInitializesMissingProject(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "generated")
	p, initialized, err := OpenOrInit(dir, InitOptions{Title: "Generated Novel"})
	if err != nil {
		t.Fatal(err)
	}
	if !initialized {
		t.Fatal("initialized = false, want true")
	}
	if p.Config.Title != "Generated Novel" {
		t.Errorf("title = %q, want Generated Novel", p.Config.Title)
	}
	if _, err := os.Stat(filepath.Join(dir, "story.toml")); err != nil {
		t.Fatalf("story.toml was not generated: %v", err)
	}
}

func TestOpenOrInitPreservesExistingFiles(t *testing.T) {
	dir := t.TempDir()
	draft := filepath.Join(dir, "draft.md")
	if err := os.WriteFile(draft, []byte("# Chapter One\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, initialized, err := OpenOrInit(dir, InitOptions{}); err != nil {
		t.Fatal(err)
	} else if !initialized {
		t.Fatal("initialized = false, want true")
	}

	got, err := os.ReadFile(draft)
	if err != nil {
		t.Fatalf("existing draft was not preserved: %v", err)
	}
	if string(got) != "# Chapter One\n" {
		t.Errorf("draft content = %q", got)
	}
}

func TestOpenOrInitOpensExistingProject(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "novel")
	created, err := Init(dir, InitOptions{Title: "Existing Novel"})
	if err != nil {
		t.Fatal(err)
	}

	opened, initialized, err := OpenOrInit(dir, InitOptions{Title: "Ignored"})
	if err != nil {
		t.Fatal(err)
	}
	if initialized {
		t.Fatal("initialized = true, want false")
	}
	if opened.Config.ProjectID != created.Config.ProjectID {
		t.Errorf("project_id = %q, want %q", opened.Config.ProjectID, created.Config.ProjectID)
	}
	if opened.Config.Title != "Existing Novel" {
		t.Errorf("title = %q, want Existing Novel", opened.Config.Title)
	}
}
