package compiler_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/compiler"
	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/project"
)

type failingEntityDecider struct{}

func (failingEntityDecider) Decide(context.Context, decision.Request) (decision.Response, error) {
	return decision.Response{}, errors.New("decision unavailable")
}
func (failingEntityDecider) CheckReady(context.Context, string) (string, error) {
	return "laya:en", nil
}
func (failingEntityDecider) Models(context.Context) ([]decision.ModelInfo, error) {
	return []decision.ModelInfo{{Name: "laya:en"}}, nil
}

func TestLayaEntityFailureDoesNotCreateCanonicalArtifacts(t *testing.T) {
	p, st := buildTestProject(t)
	seedEntityReverseIndex(t, p, st)
	paths := []string{p.Path(filepath.Join(project.ModelDir, "entities.jsonl")), p.Path(filepath.Join(project.ModelDir, "occurrences.jsonl"))}
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("remove seeded empty artifact %s: %v", path, err)
		}
	}
	_, err := compiler.Compile(context.Background(), p, st, compiler.Options{Layer: compiler.LayerEntities, DecisionClient: failingEntityDecider{}, DecisionModel: "laya:en"})
	if err == nil {
		t.Fatal("expected decision failure")
	}
	for _, path := range paths {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("failed decision created canonical artifact: %s (%v)", path, err)
		}
	}
}
