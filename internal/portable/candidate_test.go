package portable

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/candidatebinding"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/taskcontract"
)

func candidatePortableFixture(t *testing.T) (*project.Project, []candidate.Record, candidate.Selection) {
	t.Helper()
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	chapter := &manuscript.Chapter{ID: "ch-0001", Order: 1, Title: "One", File: "chapters/ch-0001.md", SourceKey: "one.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, ParagraphID: "p-one", Text: "Mara arrives."}}}
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapter); err != nil {
		t.Fatal(err)
	}
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), manuscript.TOC{Version: 1, Chapters: []manuscript.TOCEntry{{ID: chapter.ID, Order: chapter.Order, Title: chapter.Title, File: chapter.File, SourceKey: chapter.SourceKey}}}); err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	if err := repo.StoreBaseline([]*manuscript.Chapter{chapter}); err != nil {
		t.Fatal(err)
	}
	_, references, err := repo.EvidenceSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	evidence := []taskcontract.Citation{}
	for _, ref := range references {
		evidence = append(evidence, taskcontract.Citation{ParagraphID: ref.ParagraphID, ParagraphRevisionID: ref.ParagraphRevisionID, SourceRevisionID: ref.SourceRevisionID})
	}
	records := []candidate.Record{}
	for _, name := range []string{"original", "alternative"} {
		payload, err := json.Marshal(map[string]any{"version": "story-task-result-v1", "kind": "chapter-summary", "outcome": "ambiguous", "citations": []candidate.Citation{}, "payload": map[string]any{"summary": "", "claims": []any{}}, "executor": map[string]any{"host": name}})
		if err != nil {
			t.Fatal(err)
		}
		contract, err := taskcontract.NewContract("chapter-summary", "chapter-summary:ch-0001", "ch-0001", "source", "", evidence, nil)
		if err != nil {
			t.Fatal(err)
		}
		rawContract, _ := json.Marshal(contract)
		run, _, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: "request-" + name, Goal: contract.Kind, ScopeJSON: `{"chapter_id":"ch-0001"}`, SourceSignature: contract.SourceSignature, PlanVersion: candidatebinding.CandidatePlanVersion, Tasks: []manuscriptrepo.TaskDefinition{{Signature: "signature-" + name, Instruction: taskcontract.Instruction(contract), ContractJSON: string(rawContract)}}})
		if err != nil {
			t.Fatal(err)
		}
		task, err := repo.NextTask(run.ID)
		if err != nil || task == nil {
			t.Fatalf("issued task: %#v %v", task, err)
		}
		provenance, _ := json.Marshal(map[string]any{"host": name})
		record, created, err := candidate.PublishLocked(p.Dir, candidate.Input{LogicalKey: contract.LogicalKey, Kind: contract.Kind, ChapterID: contract.ChapterID, RunID: run.ID, TaskID: task.ID, TaskSignature: task.Signature, SourceSignature: contract.SourceSignature, ContractVersion: contract.Version, InstructionVersion: contract.InstructionVersion, SubmissionKey: "key-" + name, Submission: string(payload), Contract: rawContract, Payload: payload, Citations: []candidate.Citation{}, Provenance: provenance})
		if err != nil || !created {
			t.Fatalf("publish fixture: %#v %v %v", record, created, err)
		}
		if err := repo.Submit(task.ID, record.SubmissionKey, record.Submission); err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
	}
	selection, err := candidate.SelectLocked(p.Dir, records[1].ID, records[0].ID, "", records[1].PayloadHash, "Use this alternative.")
	if err != nil {
		t.Fatal(err)
	}
	if err := candidatebinding.ValidateRepository(p.Dir, repo); err != nil {
		t.Fatalf("fixture bindings: %v", err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	return p, records, selection
}

func TestPortableAndBackupPreserveCandidateAlternativesAndSelectionsExactly(t *testing.T) {
	p, records, selection := candidatePortableFixture(t)
	directory := filepath.Join(t.TempDir(), "export")
	manifest, err := Export(p, directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{candidate.Path, candidate.SelectionsPath} {
		if manifest.Files[rel] == "" {
			t.Fatalf("export omitted %s", rel)
		}
	}
	restored, err := Restore(directory, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	if err := Backup(p, backup); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{candidate.Path, candidate.SelectionsPath} {
		expected, err := os.ReadFile(p.Path(rel))
		if err != nil {
			t.Fatal(err)
		}
		for _, root := range []string{restored.Dir, backup} {
			actual, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil || !bytes.Equal(actual, expected) {
				t.Fatalf("%s changed canonical %s: %v", root, rel, err)
			}
		}
	}
	loaded, err := candidate.Load(restored.Dir)
	if err != nil || len(loaded) != 2 {
		t.Fatalf("restored alternatives: %#v %v", loaded, err)
	}
	selections, err := candidate.LoadSelections(restored.Dir)
	if err != nil {
		t.Fatal(err)
	}
	effective, revision, found, err := candidate.EffectiveState(loaded, selections, records[0].LogicalKey)
	if err != nil || !found || effective.ID != records[1].ID || revision != selection.ID {
		t.Fatalf("restored selection: %#v %s %v", effective, revision, err)
	}
}

func TestVerifyRejectsCorruptCandidateSemanticsDespiteCorrectManifestHashes(t *testing.T) {
	for _, change := range []string{"candidate-hash", "selection-reference", "unlisted-canonical-journal"} {
		t.Run(change, func(t *testing.T) {
			p, records, selection := candidatePortableFixture(t)
			directory := filepath.Join(t.TempDir(), "export")
			manifest, err := Export(p, directory)
			if err != nil {
				t.Fatal(err)
			}
			path := candidate.Path
			var data []byte
			switch change {
			case "candidate-hash":
				records[0].PayloadHash = "sha256:wrong"
				for _, record := range records {
					raw, _ := json.Marshal(record)
					data = append(append(data, raw...), '\n')
				}
			case "selection-reference":
				path = candidate.SelectionsPath
				selection.CandidateID = "candidate-missing"
				data, _ = json.Marshal(selection)
			case "unlisted-canonical-journal":
				delete(manifest.Files, candidate.Path)
			}
			if data != nil {
				if err := os.WriteFile(filepath.Join(directory, filepath.FromSlash(path)), data, 0o600); err != nil {
					t.Fatal(err)
				}
				manifest.Files[path], err = fileHash(filepath.Join(directory, filepath.FromSlash(path)))
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := writeManifest(directory, manifest); err != nil {
				t.Fatal(err)
			}
			if _, err := Verify(directory); !errors.Is(err, ErrInvalidExport) {
				t.Fatalf("Verify accepted invalid candidate state: %v", err)
			}
			into := filepath.Join(t.TempDir(), "restored")
			if _, err := Restore(directory, into); !errors.Is(err, ErrInvalidExport) {
				t.Fatalf("Restore accepted invalid state: %v", err)
			}
			if _, err := os.Stat(into); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failed preflight mutated destination: %v", err)
			}
		})
	}
}

func TestExportRejectsInvalidCandidateBeforeCreatingDestination(t *testing.T) {
	p, _, _ := candidatePortableFixture(t)
	if err := os.WriteFile(p.Path(candidate.Path), []byte("{\"version\":\"future\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	into := filepath.Join(t.TempDir(), "export")
	if _, err := Export(p, into); err == nil {
		t.Fatal("export accepted invalid candidate journal")
	}
	if _, err := os.Stat(into); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed preflight mutated export destination: %v", err)
	}
}

func TestVerifyRejectsCandidateTaskBindingForgeryWithCorrectFileHashes(t *testing.T) {
	for _, change := range []string{"contract", "task", "provenance", "submission-key", "missing-publication", "historical-reference"} {
		t.Run(change, func(t *testing.T) {
			p, records, _ := candidatePortableFixture(t)
			directory := filepath.Join(t.TempDir(), "export")
			manifest, err := Export(p, directory)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "missing-publication":
				for _, path := range []string{candidate.Path, candidate.SelectionsPath} {
					if err := os.Remove(filepath.Join(directory, filepath.FromSlash(path))); err != nil {
						t.Fatal(err)
					}
					delete(manifest.Files, path)
				}
			case "historical-reference":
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
					if record.Table == "block_occurrences" {
						manifest.Counts["block_occurrences"]--
						continue
					}
					if err := encoder.Encode(record); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(path, changed.Bytes(), 0o600); err != nil {
					t.Fatal(err)
				}
				manifest.Files[durableJSONLPath], err = fileHash(path)
				if err != nil {
					t.Fatal(err)
				}
			default:
				switch change {
				case "contract":
					contract, err := taskcontract.DecodeContract(string(records[0].Contract))
					if err != nil {
						t.Fatal(err)
					}
					var object map[string]any
					if err := json.Unmarshal(records[0].Contract, &object); err != nil {
						t.Fatal(err)
					}
					object["max_submission_bytes"] = contract.MaxSubmissionBytes - 1
					records[0].Contract, _ = json.Marshal(object)
				case "task":
					records[0].TaskID = "task-unknown"
				case "provenance":
					records[0].Provenance = json.RawMessage(`{"host":"forged"}`)
				case "submission-key":
					records[0].SubmissionKey = "different-key"
				}
				var changed bytes.Buffer
				for _, record := range records {
					raw, _ := json.Marshal(record)
					changed.Write(raw)
					changed.WriteByte('\n')
				}
				path := filepath.Join(directory, filepath.FromSlash(candidate.Path))
				if err := os.WriteFile(path, changed.Bytes(), 0o600); err != nil {
					t.Fatal(err)
				}
				manifest.Files[candidate.Path], err = fileHash(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := writeManifest(directory, manifest); err != nil {
				t.Fatal(err)
			}
			if err := candidate.Validate(directory); err != nil {
				t.Fatalf("fixture must pass standalone candidate journal checks: %v", err)
			}
			if _, err := Verify(directory); !errors.Is(err, ErrInvalidExport) {
				t.Fatalf("cross-binding forgery verified: %v", err)
			}
			into := filepath.Join(t.TempDir(), "restored")
			if _, err := Restore(directory, into); !errors.Is(err, ErrInvalidExport) {
				t.Fatalf("cross-binding forgery restored: %v", err)
			}
			if _, err := os.Stat(into); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failed cross-binding preflight mutated target: %v", err)
			}
		})
	}
}

func TestExportChecksCandidateTaskBindingBeforeCreatingDestination(t *testing.T) {
	p, records, _ := candidatePortableFixture(t)
	records[0].ContractVersion = "other-version"
	var changed bytes.Buffer
	for _, record := range records {
		raw, _ := json.Marshal(record)
		changed.Write(raw)
		changed.WriteByte('\n')
	}
	if err := os.WriteFile(p.Path(candidate.Path), changed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := candidate.Validate(p.Dir); err != nil {
		t.Fatalf("fixture journal checks: %v", err)
	}
	into := filepath.Join(t.TempDir(), "export")
	if _, err := Export(p, into); err == nil {
		t.Fatal("export accepted forged task binding")
	}
	if _, err := os.Stat(into); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed export cross-binding check mutated target: %v", err)
	}
}
