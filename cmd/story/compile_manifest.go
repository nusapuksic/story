package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nusapuksic/story/internal/compiler"
	"github.com/nusapuksic/story/internal/project"
)

const decisionCompileVersion = 2

type compileManifest struct {
	Version    int    `json:"version"`
	Model      string `json:"decision_model"`
	Templates  string `json:"decision_templates"`
	Complete   bool   `json:"complete"`
	CompiledAt string `json:"compiled_at"`
}

func compileManifestPath(p *project.Project) string {
	return p.Path(filepath.Join(project.ModelDir, "compile-manifest.json"))
}

// Legacy artifacts have no decision provenance. A full forced run must replace
// them before partial compiles can depend on their records.
func checkCompileManifest(p *project.Project, model, layer, chapterID string, force bool) error {
	data, err := os.ReadFile(compileManifestPath(p))
	if err == nil {
		var manifest compileManifest
		if err := json.Unmarshal(data, &manifest); err != nil || manifest.Version != decisionCompileVersion {
			if layer == "" && chapterID == "" && force {
				return nil
			}
			return errors.New("compiled model has an unsupported manifest; run `story compile --force` for a full Laya recompile")
		}
		if manifest.Model != model {
			if layer == "" && chapterID == "" && force {
				return nil
			}
			return fmt.Errorf("compiled model uses decision checkpoint %q, current project selects %q; run `story compile --force`", manifest.Model, model)
		}
		if manifest.Templates != compiler.DecisionTemplateSignature(p) {
			if layer == "" && chapterID == "" && force {
				return nil
			}
			return errors.New("decision question templates changed; run `story compile --force` to rebuild decision-dependent records")
		}
		if !manifest.Complete {
			if layer == "" && chapterID == "" && force {
				return nil
			}
			return errors.New("the decision compile is incomplete; run `story compile --force` without --layer or --chapter before partial compiles")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read compile manifest: %w", err)
	}
	entries, err := os.ReadDir(p.Path(project.ModelDir))
	if err != nil {
		return fmt.Errorf("inspect compiled model: %w", err)
	}
	legacy := false
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil {
			return statErr
		}
		if info.Size() > 0 {
			legacy = true
			break
		}
	}
	if legacy && (layer != "" || chapterID != "" || !force) {
		return errors.New("existing compiled artifacts predate Laya; run `story compile --force` without --layer or --chapter to rebuild them")
	}
	return nil
}

func writeCompileManifest(p *project.Project, model string, complete bool) error {
	return writeCompileManifestState(p, model, complete, true)
}

// Mark a full rebuild incomplete before it can promote any layer. This also
// distinguishes an interrupted new compile from pre-Laya artifacts on retry.
func beginCompileManifest(p *project.Project, model string, full bool) error {
	if full {
		return writeCompileManifestState(p, model, false, false)
	}
	if _, err := os.Stat(compileManifestPath(p)); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeCompileManifestState(p, model, false, false)
}

func writeCompileManifestState(p *project.Project, model string, complete, preserveComplete bool) error {
	path := compileManifestPath(p)
	if !complete && preserveComplete {
		if data, err := os.ReadFile(path); err == nil {
			var previous compileManifest
			if json.Unmarshal(data, &previous) == nil && previous.Version == decisionCompileVersion && previous.Model == model && previous.Templates == compiler.DecisionTemplateSignature(p) {
				complete = previous.Complete
			}
		}
	}
	data, err := json.MarshalIndent(compileManifest{
		Version: decisionCompileVersion, Model: model, Templates: compiler.DecisionTemplateSignature(p), Complete: complete,
		CompiledAt: time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".compile-manifest-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
