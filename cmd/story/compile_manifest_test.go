package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/project"
)

func TestLegacyCompiledArtifactsRequireFullForce(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "novel"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Path(filepath.Join(project.ModelDir, "scenes.jsonl")), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		layer, chapter string
		force          bool
	}{
		{"", "", false}, {"scenes", "", true}, {"", "ch-0001", true},
	} {
		if err := checkCompileManifest(p, "laya:en", tc.layer, tc.chapter, tc.force); err == nil || !strings.Contains(err.Error(), "story compile --force") {
			t.Fatalf("checkCompileManifest(%q,%q,%t) = %v", tc.layer, tc.chapter, tc.force, err)
		}
	}
	if err := checkCompileManifest(p, "laya:en", "", "", true); err != nil {
		t.Fatalf("full forced compile should be allowed: %v", err)
	}
	if err := writeCompileManifest(p, "laya:en", true); err != nil {
		t.Fatal(err)
	}
	if err := checkCompileManifest(p, "laya:en", "scenes", "ch-0001", false); err != nil {
		t.Fatalf("partial compile after migration: %v", err)
	}
	if err := checkCompileManifest(p, "laya:multilingual", "scenes", "", false); err == nil {
		t.Fatal("checkpoint change should require a full recompile")
	}
	promptPath := p.Path(filepath.Join(project.PromptsDir, "decision-questions.md"))
	f, err := os.OpenFile(promptPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\nProject-specific clarification guidance.\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := checkCompileManifest(p, "laya:en", "scenes", "", false); err == nil {
		t.Fatal("question prompt change should require a full recompile")
	}
	if err := writeCompileManifest(p, "laya:en", true); err != nil {
		t.Fatal(err)
	}
	extractionPrompt := p.Path(filepath.Join(project.PromptsDir, "scene-extraction.md"))
	f, err = os.OpenFile(extractionPrompt, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\nProject-specific scene-card guidance.\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := checkCompileManifest(p, "laya:en", "scene-cards", "", false); err == nil {
		t.Fatal("scene extraction prompt change should require a full recompile")
	}
}

func TestIncompleteDecisionCompileBlocksPartialWork(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "novel"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := beginCompileManifest(p, "laya:en", true); err != nil {
		t.Fatal(err)
	}
	if err := checkCompileManifest(p, "laya:en", "scenes", "", false); err == nil || !strings.Contains(err.Error(), "story compile --force") {
		t.Fatalf("partial compile after incomplete run = %v", err)
	}
	if err := checkCompileManifest(p, "laya:en", "", "", true); err != nil {
		t.Fatalf("full forced recompile should be allowed: %v", err)
	}
	if err := writeCompileManifest(p, "laya:en", true); err != nil {
		t.Fatal(err)
	}
	if err := beginCompileManifest(p, "laya:en", true); err != nil {
		t.Fatal(err)
	}
	if err := checkCompileManifest(p, "laya:en", "scenes", "", false); err == nil {
		t.Fatal("interrupted full recompile left a complete manifest")
	}
}
