package portable

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
)

func TestExportVerifyRestoreRoundTrip(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	p, err := project.Init(source, project.InitOptions{Title: "Portable Story"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authorcontext.Apply(p.Dir, authorcontext.Proposal{Action: "create", Kind: "intent", Text: "draft intent"}, authorcontext.Authorization{Actor: "author", Source: "explicit test instruction"}); err != nil {
		t.Fatal(err)
	}
	exportDir := filepath.Join(t.TempDir(), "export")
	manifest, err := Export(p, exportDir)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if manifest.Format != FormatVersion || manifest.Files["author/context.jsonl"] == "" {
		t.Fatalf("manifest = %#v", manifest)
	}
	if _, ok := manifest.Files[project.StoryDBPath]; ok {
		t.Fatal("portable export must not embed story.sqlite")
	}
	if manifest.Files[durableJSONLPath] == "" || manifest.Counts["project_metadata"] != 2 {
		t.Fatalf("durable JSONL manifest = %#v", manifest)
	}
	verified, err := Verify(exportDir)
	if err != nil || verified.ProjectID != p.Config.ProjectID {
		t.Fatalf("Verify = %#v, %v", verified, err)
	}
	restored, err := Restore(exportDir, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.Config.ProjectID != p.Config.ProjectID {
		t.Fatalf("restored project id = %s", restored.Config.ProjectID)
	}
	if _, err := os.Stat(restored.Path(project.IndexPath)); err != nil {
		t.Fatalf("restored index not rebuilt: %v", err)
	}
	originalContext, err := os.ReadFile(p.Path(authorcontext.RelativePath))
	if err != nil {
		t.Fatal(err)
	}
	restoredContext, err := os.ReadFile(restored.Path(authorcontext.RelativePath))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(originalContext, restoredContext) {
		t.Fatal("restore changed the canonical author journal")
	}
}

func TestExportRejectsInvalidAuthorJournalBeforeCreatingDestination(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "source"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.Path("author"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Path(authorcontext.RelativePath), []byte("{\"statement\":\"unversioned\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "export")
	if _, err := Export(p, destination); err == nil {
		t.Fatal("Export accepted an invalid author journal")
	}
	if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Export mutated destination: %v", err)
	}
}

func TestVerifyRejectsInvalidAuthorJournalWithCorrectHash(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "source"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "export")
	manifest, err := Export(p, destination)
	if err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(destination, filepath.FromSlash(authorcontext.RelativePath))
	if err := os.MkdirAll(filepath.Dir(journal), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journal, []byte("{\"statement\":\"unversioned\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(journal)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Files[authorcontext.RelativePath] = hash
	if err := writeManifest(destination, manifest); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(destination); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("Verify = %v, want invalid export", err)
	}
	into := filepath.Join(t.TempDir(), "restored")
	if _, err := Restore(destination, into); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("Restore = %v, want invalid export", err)
	}
	if _, err := os.Stat(into); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Restore mutated destination: %v", err)
	}
}

func TestPortableJSONLPreservesIssuedTasks(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	p, err := project.Init(source, project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	contract := `{"version":"analysis-task-v1","goal":"scene-analysis"}`
	run, _, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: "request", Goal: "scene-analysis", ScopeJSON: `{}`, SourceSignature: "source", PlanVersion: "analysis-plan-v1", Tasks: []manuscriptrepo.TaskDefinition{{Signature: "task", Instruction: "work", ContractJSON: contract}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.NextTask(run.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	exportDir := filepath.Join(t.TempDir(), "export")
	if _, err := Export(p, exportDir); err != nil {
		t.Fatal(err)
	}
	restored, err := Restore(exportDir, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	repo, err = manuscriptrepo.Open(restored.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	status, err := repo.Status(run.ID)
	if err != nil || status.TaskCounts.Issued != 1 {
		t.Fatalf("restored task status = %#v, %v", status, err)
	}
	if status.Run.PlanVersion != "analysis-plan-v1" {
		t.Fatalf("restored plan version = %q", status.Run.PlanVersion)
	}
	task, err := repo.NextTask(run.ID)
	if err != nil || task == nil || task.ContractJSON != contract || task.Signature != "task" {
		t.Fatalf("restored contract = %#v, %v", task, err)
	}
}

func TestRestoreOlderV1ExportDefaultsLegacyTaskFields(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "source"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	run, _, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: "request", Goal: "scene-analysis", ScopeJSON: `{}`, SourceSignature: "source", Tasks: []manuscriptrepo.TaskDefinition{{Signature: "task", Instruction: "legacy work"}}})
	if err != nil {
		t.Fatal(err)
	}
	issued, err := repo.NextTask(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	chapter := &manuscript.Chapter{ID: "ch-0001", Order: 1, Title: "Legacy", File: "chapters/ch-0001.md", SourceKey: "legacy.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, ParagraphID: "p-legacy", Text: "Legacy prose."}}}
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapter); err != nil {
		t.Fatal(err)
	}
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), manuscript.TOC{Version: 1, Chapters: []manuscript.TOCEntry{{ID: chapter.ID, Order: chapter.Order, Title: chapter.Title, File: chapter.File, SourceKey: chapter.SourceKey}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CommitSync(manuscriptrepo.SyncInput{Signature: "legacy-sync-content", MatchingPolicyVersion: "test", Chapters: []*manuscript.Chapter{chapter}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(t.TempDir(), "export")
	manifest, err := Export(p, directory)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, filepath.FromSlash(durableJSONLPath))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var old bytes.Buffer
	encoder := json.NewEncoder(&old)
	for {
		var record durableRecord
		if err := decoder.Decode(&record); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if record.Table == "analysis_runs" {
			delete(record.Row, "plan_version")
		}
		if record.Table == "analysis_tasks" {
			delete(record.Row, "contract_json")
		}
		if record.Table == "sync_runs" {
			delete(record.Row, "content_signature")
		}
		if err := encoder.Encode(record); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, old.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest.Files[durableJSONLPath], err = fileHash(path)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Format = LegacyFormatVersion
	if err := writeManifest(directory, manifest); err != nil {
		t.Fatal(err)
	}
	restored, err := Restore(directory, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	repo, err = manuscriptrepo.Open(restored.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	if signature, err := repo.CurrentSignature(); err != nil || signature != "legacy-sync-content" {
		t.Fatalf("restored legacy sync content signature: %q %v", signature, err)
	}
	status, err := repo.Status(run.ID)
	if err != nil || status.Run.PlanVersion != manuscriptrepo.LegacyPlanVersion {
		t.Fatalf("legacy run: %#v %v", status, err)
	}
	task, err := repo.NextTask(run.ID)
	if err != nil || task == nil || task.ID != issued.ID || task.ContractJSON != "" || task.Signature != issued.Signature {
		t.Fatalf("legacy task: %#v %v", task, err)
	}
	if err := repo.Submit(task.ID, "key", `{"outcome":"ambiguous"}`); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyEnforcesPortableTaskFormatBoundary(t *testing.T) {
	for _, scenario := range []string{"v2-missing-plan", "v2-missing-contract", "v1-modern-plan", "v1-contract"} {
		t.Run(scenario, func(t *testing.T) {
			p, err := project.Init(filepath.Join(t.TempDir(), "source"), project.InitOptions{})
			if err != nil {
				t.Fatal(err)
			}
			repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: "request", Goal: "scene-analysis", ScopeJSON: `{}`, SourceSignature: "source", PlanVersion: "analysis-plan-v1", Tasks: []manuscriptrepo.TaskDefinition{{Signature: "task", Instruction: "work", ContractJSON: `{}`}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := repo.Close(); err != nil {
				t.Fatal(err)
			}
			directory := filepath.Join(t.TempDir(), "export")
			manifest, err := Export(p, directory)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(directory, filepath.FromSlash(durableJSONLPath))
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			decoder := json.NewDecoder(bytes.NewReader(data))
			decoder.UseNumber()
			var changed bytes.Buffer
			encoder := json.NewEncoder(&changed)
			for {
				var record durableRecord
				if err := decoder.Decode(&record); errors.Is(err, io.EOF) {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				if scenario == "v2-missing-plan" && record.Table == "analysis_runs" {
					delete(record.Row, "plan_version")
				}
				if scenario == "v2-missing-contract" && record.Table == "analysis_tasks" {
					delete(record.Row, "contract_json")
				}
				if scenario == "v1-modern-plan" && record.Table == "analysis_tasks" {
					record.Row["contract_json"] = ""
				}
				if scenario == "v1-contract" && record.Table == "analysis_runs" {
					record.Row["plan_version"] = manuscriptrepo.LegacyPlanVersion
				}
				if err := encoder.Encode(record); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, changed.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			manifest.Files[durableJSONLPath], err = fileHash(path)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "v1-modern-plan" || scenario == "v1-contract" {
				manifest.Format = LegacyFormatVersion
			}
			if err := writeManifest(directory, manifest); err != nil {
				t.Fatal(err)
			}
			if _, err := Verify(directory); !errors.Is(err, ErrInvalidExport) {
				t.Fatalf("Verify = %v, want invalid export", err)
			}
		})
	}
}

func TestVerifyRejectsChangedPayloadAndRestoreRejectsNonemptyDestination(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	p, err := project.Init(source, project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	exportDir := filepath.Join(t.TempDir(), "export")
	if _, err := Export(p, exportDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exportDir, "story.toml"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(exportDir); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("Verify error = %v, want invalid export", err)
	}
	validExport := filepath.Join(t.TempDir(), "valid-export")
	if _, err := Export(p, validExport); err != nil {
		t.Fatal(err)
	}

	into := filepath.Join(t.TempDir(), "nonempty")
	if err := os.MkdirAll(into, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(into, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(validExport, into); !errors.Is(err, project.ErrNotEmpty) {
		t.Fatalf("Restore error = %v, want destination not empty", err)
	}
}

func TestBackupCopiesDurableAndCanonicalFiles(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	p, err := project.Init(source, project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.Path("author"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Path("author/context.jsonl"), []byte("note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	if err := Backup(p, backup); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"story.toml", project.StoryDBPath, "author/context.jsonl"} {
		if _, err := os.Stat(filepath.Join(backup, rel)); err != nil {
			t.Errorf("backup missing %s: %v", rel, err)
		}
	}
}
