package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/config"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/retrieval"
	"github.com/nusapuksic/story/internal/review"
)

func TestPhase5CProductionDependencyBoundary(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Go's production dependency graph excludes test-only imports and detects
	// indirect coupling that an import grep in cmd/story would miss.
	cmd := exec.CommandContext(ctx, "go", "list", "-deps", ".")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("inspect production dependency graph: %v\n%s", err, output)
	}
	for _, dependency := range strings.Fields(string(output)) {
		for _, retired := range []string{"compiler", "query", "provider", "decision", "envconfig"} {
			if dependency == "github.com/nusapuksic/story/internal/"+retired {
				t.Errorf("production CLI still depends on retired inference package %s", dependency)
			}
		}
	}
}

func TestPhase5CProviderFreeLifecycleAndRoundTrip(t *testing.T) {
	for _, historical := range []bool{false, true} {
		name := "absent-settings"
		if historical {
			name = "broken-historical-settings"
		}
		t.Run(name, func(t *testing.T) {
			endpoint := phase5CForbiddenEndpoint(t)
			dir := filepath.Join(t.TempDir(), "project")
			phase5CRequireCLI(t, dir, "init", dir, "--title", "Provider-free")
			source := filepath.Join(t.TempDir(), "draft.md")
			phase5CWrite(t, source, "# Journey\n\nMara travels.\n")
			phase5CRequireCLI(t, dir, "import", "md", source, "--single-chapter")
			if historical {
				phase5CAppendHistoricalSettings(t, dir, endpoint)
			}
			for _, args := range [][]string{
				{"doctor"}, {"config", "validate"}, {"config", "show"}, {"status"},
				{"sync", "--dry-run"}, {"sync"}, {"recover"}, {"migrate", "--dry-run"},
				{"inspect", "chapter", "ch-0001"}, {"compile", "status"},
			} {
				phase5CRequireCLI(t, dir, args...)
			}
			for _, args := range [][]string{{"ask", "Where is Mara?"}, {"llm", "doctor"}, {"doctor", "llm", "doctor"}} {
				if _, err := phase4CLI(t, dir, args...); err == nil {
					t.Fatalf("retired command succeeded: %v", args)
				}
			}
			before := phase5CEvidence(t, dir)
			phase5CWrite(t, filepath.Join(dir, "manuscript", "chapters", "ch-0001.md"), "# Journey\n\nMara travels onward.\n")
			phase5CRequireCLI(t, dir, "sync", "--dry-run")
			phase5CRequireCLI(t, dir, "sync")
			synchronized := phase5CEvidence(t, dir)
			if len(before.ManuscriptEvidence) != 1 || len(synchronized.ManuscriptEvidence) != 1 ||
				before.ManuscriptEvidence[0].ParagraphID != synchronized.ManuscriptEvidence[0].ParagraphID ||
				before.ManuscriptEvidence[0].ParagraphRevisionID == synchronized.ManuscriptEvidence[0].ParagraphRevisionID {
				t.Fatal("explicit sync did not preserve identity while revising manuscript evidence")
			}
			before = synchronized
			file := filepath.Join(t.TempDir(), "result.json")
			for _, force := range []bool{false, true} {
				args := []string{"compile", "--goal", "scene-analysis"}
				if force {
					args = append(args, "--force")
				}
				var started analysis.StartResult
				if err := json.Unmarshal(phase5CRequireCLI(t, dir, args...), &started); err != nil {
					t.Fatal(err)
				}
				if started.NextTask == nil || started.NextTask.Contract == nil {
					t.Fatal("missing scene task contract")
				}
				writeSupportedPhase5Result(t, *started.NextTask.Contract, file)
				phase5CRequireCLI(t, dir, "tasks", "submit", started.NextTask.ID, "--file", file)
				phase5CRequireCLI(t, dir, "tasks", "status", started.Run.ID)
			}
			records, err := candidate.Load(dir)
			if err != nil || len(records) != 2 {
				t.Fatalf("immutable refresh alternatives: %d %v", len(records), err)
			}
			phase5CRequireCLI(t, dir, "review", "accept", "candidate:"+records[0].ID)
			phase5CRequireCLI(t, dir, "analysis", "select", records[1].ID)
			phase5CRequireCLI(t, dir, "index", "rebuild")
			exported, restored, backup := filepath.Join(t.TempDir(), "export"), filepath.Join(t.TempDir(), "restored"), filepath.Join(t.TempDir(), "backup")
			phase5CRequireCLI(t, dir, "backup", backup)
			phase5CRequireCLI(t, dir, "export", exported)
			phase5CRequireCLI(t, dir, "export", "verify", exported)
			phase5CRequireCLI(t, dir, "export", "restore", exported, "--into", restored)
			for _, copyDir := range []string{backup, restored} {
				if copyDir == backup {
					// Operational backups omit the disposable index. Inspection
					// must not repair it implicitly; rebuilding is an explicit write.
					phase5CRequireCLI(t, copyDir, "index", "rebuild")
				}
				phase5CRequireCLI(t, copyDir, "doctor")
				phase5CRequireCLI(t, copyDir, "config", "validate")
				after := phase5CEvidence(t, copyDir)
				if !reflect.DeepEqual(before.ManuscriptEvidence, after.ManuscriptEvidence) {
					t.Fatalf("round trip changed manuscript IDs/revision citations: %s", copyDir)
				}
				for _, rel := range []string{candidate.Path, candidate.SelectionsPath, "reviews/decisions.jsonl"} {
					original, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
					if err != nil {
						t.Fatal(err)
					}
					copied, err := os.ReadFile(filepath.Join(copyDir, filepath.FromSlash(rel)))
					if err != nil || string(original) != string(copied) {
						t.Fatalf("round trip changed canonical %s: %v", rel, err)
					}
				}
				var selected candidate.View
				if err := json.Unmarshal(phase5CRequireCLI(t, copyDir, "analysis", "show", records[1].ID), &selected); err != nil {
					t.Fatal(err)
				}
				if !selected.Effective || selected.ReviewStatus != "unreviewed" || selected.Freshness != "fresh" {
					t.Fatalf("selection/review binding changed: %+v", selected)
				}
				var accepted review.Item
				if err := json.Unmarshal(phase5CRequireCLI(t, copyDir, "review", "show", "candidate:"+records[0].ID), &accepted); err != nil {
					t.Fatal(err)
				}
				if accepted.Status != "accepted" || "sha256:"+accepted.BaseHash != records[0].PayloadHash {
					t.Fatalf("original review binding changed: status=%s hash=%s", accepted.Status, accepted.BaseHash)
				}
			}
			cfg, err := os.ReadFile(filepath.Join(dir, "story.toml"))
			if err != nil {
				t.Fatal(err)
			}
			phase5CWrite(t, filepath.Join(dir, "story.toml"), strings.Replace(string(cfg), "submission_limit_bytes = 262144", "submission_limit_bytes = 262145", 1))
			if _, err := phase4CLI(t, dir, "config", "validate"); err == nil {
				t.Fatal("invalid v0.2 task policy passed config validation")
			}
			phase5CWrite(t, filepath.Join(dir, "story.toml"), "version = [broken TOML")
			if _, err := phase4CLI(t, dir, "config", "validate"); err == nil {
				t.Fatal("malformed TOML passed config validation")
			}
		})
	}
}

func TestPhase5CLegacyMigrationAndReviewWithoutInference(t *testing.T) {
	endpoint := phase5CForbiddenEndpoint(t)
	dir := t.TempDir()
	cfg := config.Default("legacy-no-inference", "Legacy", "en")
	cfg.Version = 1
	cfg.Decision.BaseURL = endpoint
	cfg.LLM.Providers = map[string]config.LLMProviderConfig{"retired": {Type: "retired-protocol", BaseURL: ""}}
	cfg.LLM.Roles = map[string]config.LLMRoleConfig{"extraction": {Provider: "retired", Model: "historical"}}
	if err := config.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	const paragraphID = "p-01ARZ3NDEKTSV4RRFFQ69G5FAV"
	phase5CWrite(t, filepath.Join(dir, "manuscript", "chapters", "ch-0001.md"), "# Journey\n\n<!-- story:paragraph id=\""+paragraphID+"\" -->\nMara travels.\n")
	if err := manuscript.SaveTOC(filepath.Join(dir, "manuscript", "toc.toml"), manuscript.TOC{Version: 1, Chapters: []manuscript.TOCEntry{{ID: "ch-0001", Order: 1, Title: "Journey", File: "chapters/ch-0001.md", SourceKey: "legacy.md"}}}); err != nil {
		t.Fatal(err)
	}
	legacySummary := `{"record_type":"chapter_summary","chapter_id":"ch-0001","chapter_title":"Journey","summary":"Mara travels.","evidence":["` + paragraphID + `"],"source_records":[],"generation":{"run_id":"legacy-run","model":"historical-model","prompt_version":"v1"},"status":"generated"}` + "\n"
	phase5CWrite(t, filepath.Join(dir, "model", "summaries.jsonl"), legacySummary)
	phase5CWrite(t, filepath.Join(dir, "reviews", "decisions.jsonl"), "")
	historicalFiles := map[string]string{
		"prompts/book-summary.md":     "<!-- prompt_version: book-summary-v1 -->\r\nLocal historical prompt.\r\n",
		"model/compile-manifest.json": "{\"version\":1,\"model\":\"historical-checkpoint\",\"complete\":true}\n",
	}
	for rel, content := range historicalFiles {
		phase5CWrite(t, filepath.Join(dir, filepath.FromSlash(rel)), content)
	}
	phase5CRequireCLI(t, dir, "migrate", "--dry-run")
	phase5CRequireCLI(t, dir, "migrate")
	phase5CRequireCLI(t, dir, "recover")
	phase5CRequireCLI(t, dir, "doctor")
	phase5CRequireCLI(t, dir, "review", "accept", "chapter_summary:ch-0001")
	var original review.Item
	if err := json.Unmarshal(phase5CRequireCLI(t, dir, "review", "show", "chapter_summary:ch-0001"), &original); err != nil {
		t.Fatal(err)
	}
	phase5CRequireCLI(t, dir, "index", "rebuild")
	evidence := phase5CEvidence(t, dir)
	if len(evidence.ManuscriptEvidence) != 1 || evidence.ManuscriptEvidence[0].ParagraphID != paragraphID {
		t.Fatalf("migration lost historical paragraph identity: %+v", evidence.ManuscriptEvidence)
	}
	for _, args := range [][]string{{"inspect", "paragraph", paragraphID}, {"inspect", "summary", "ch-0001"}, {"sync"}, {"config", "validate"}} {
		phase5CRequireCLI(t, dir, args...)
	}
	exported, restored := filepath.Join(t.TempDir(), "export"), filepath.Join(t.TempDir(), "restored")
	phase5CRequireCLI(t, dir, "export", exported)
	phase5CRequireCLI(t, dir, "export", "verify", exported)
	phase5CRequireCLI(t, dir, "export", "restore", exported, "--into", restored)
	backup := filepath.Join(t.TempDir(), "backup")
	phase5CRequireCLI(t, dir, "backup", backup)
	for _, copyDir := range []string{dir, backup, restored} {
		for rel, original := range historicalFiles {
			content, err := os.ReadFile(filepath.Join(copyDir, filepath.FromSlash(rel)))
			if err != nil || string(content) != original {
				t.Fatalf("historical %s changed in %s: %q %v", rel, copyDir, content, err)
			}
		}
	}
	var roundTrip review.Item
	if err := json.Unmarshal(phase5CRequireCLI(t, restored, "review", "show", "chapter_summary:ch-0001"), &roundTrip); err != nil {
		t.Fatal(err)
	}
	if original.Status != "accepted" || roundTrip.Status != "accepted" || original.BaseHash != roundTrip.BaseHash || !reflect.DeepEqual(evidence.ManuscriptEvidence, phase5CEvidence(t, restored).ManuscriptEvidence) {
		t.Fatal("legacy review or revision evidence changed across rebuild/restore")
	}
}

func phase5CForbiddenEndpoint(t *testing.T) string {
	t.Helper()
	var attempts atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		http.Error(w, "inference is forbidden", http.StatusInternalServerError)
	}))
	t.Cleanup(func() {
		endpoint.Close()
		if attempts.Load() != 0 {
			t.Errorf("provider-free workflow attempted %d inference requests", attempts.Load())
		}
	})
	return endpoint.URL
}

func phase5CAppendHistoricalSettings(t *testing.T, dir, endpoint string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, "story.toml"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Invalid provider type and URL are deliberately preserved provenance, not
	// configuration for the v0.2 runtime. The endpoint detects accidental use.
	_, err = f.WriteString("\n[decision]\nbase_url = " + strconv.Quote(endpoint) + "\n[llm.providers.retired]\ntype = \"retired-protocol\"\nbase_url = \"\"\n[llm.roles.extraction]\nprovider = \"retired\"\nmodel = \"historical\"\n")
	if err != nil {
		t.Fatal(err)
	}
}

func phase5CWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func phase5CRequireCLI(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	data, err := phase4CLI(t, dir, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, data)
	}
	return data
}

func phase5CEvidence(t *testing.T, dir string) retrieval.EvidenceResponse {
	t.Helper()
	var evidence retrieval.EvidenceResponse
	if err := json.Unmarshal(phase5CRequireCLI(t, dir, "context", "*"), &evidence); err != nil {
		t.Fatal(err)
	}
	return evidence
}
