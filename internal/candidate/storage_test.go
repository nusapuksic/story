package candidate

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func storageInput(task, statement string) Input {
	refs := []Citation{{ParagraphID: "p-one", ParagraphRevisionID: "paragraph-revision-one", SourceRevisionID: "source-one"}}
	payload, _ := json.Marshal(map[string]any{"version": "story-task-result-v1", "kind": "chapter-summary", "outcome": "supported", "citations": refs, "payload": map[string]any{"summary": statement, "claims": []any{map[string]any{"statement": statement, "evidence": refs}}}})
	return Input{LogicalKey: "chapter-summary:ch-0001", Kind: "chapter-summary", ChapterID: "ch-0001", RunID: "run-" + task, TaskID: "task-" + task, TaskSignature: "task-signature", SourceSignature: "source-signature", ContextSignature: "context-signature", SelectionSignature: "selection-signature", ContractVersion: "story-task-v1", InstructionVersion: "story-analysis-v1", SubmissionKey: "key-" + task, Submission: " \n" + string(payload) + "\n", Contract: json.RawMessage(`{"version":"story-task-v1"}`), Payload: payload, Citations: refs, Provenance: json.RawMessage(`{"host":"test"}`)}
}

func publishStorage(t *testing.T, dir string, input Input) Record {
	t.Helper()
	record, created, err := PublishLocked(dir, input)
	if err != nil || !created {
		t.Fatalf("PublishLocked: %#v created=%v err=%v", record, created, err)
	}
	return record
}

func TestMissingCandidateJournalsAreReadOnlyAndEmpty(t *testing.T) {
	dir := t.TempDir()
	if records, err := Load(dir); err != nil || len(records) != 0 {
		t.Fatalf("Load: %v %v", records, err)
	}
	if selections, err := LoadSelections(dir); err != nil || len(selections) != 0 {
		t.Fatalf("LoadSelections: %v %v", selections, err)
	}
	if err := Validate(dir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("read created files: %v %v", entries, err)
	}
}

func TestCandidatePublicationIsImmutableAndTaskRetriesAreIdempotent(t *testing.T) {
	dir := t.TempDir()
	input := storageInput("one", "Mara arrives.")
	first := publishStorage(t, dir, input)
	if !validateID(first.ID, "candidate-") || first.CreatedAt == "" || first.Submission != input.Submission || first.SubmissionHash != hash([]byte(input.Submission)) {
		t.Fatalf("code-owned envelope: %#v", first)
	}
	canonical, expectedHash, err := HashPayload(input.Payload)
	if err != nil || first.PayloadHash != expectedHash || !bytes.Equal(first.Payload, canonical) {
		t.Fatalf("payload hash: %#v %v", first, err)
	}
	before, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(Path)))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{input.SubmissionKey, "another-retry-key"} {
		input.SubmissionKey = key
		retried, created, err := PublishLocked(dir, input)
		if err != nil || created || retried.ID != first.ID {
			t.Fatalf("retry: %#v %v %v", retried, created, err)
		}
	}
	stored, found, err := FindSubmission(dir, first.TaskID, first.SubmissionKey)
	if err != nil || !found || stored.ID != first.ID {
		t.Fatalf("submission lookup: %#v %v %v", stored, found, err)
	}
	if _, found, err := FindSubmission(dir, first.TaskID, "unknown"); err != nil || found {
		t.Fatalf("unknown key: %v %v", found, err)
	}
	after, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(Path)))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("retry changed journal: %v", err)
	}
	different := storageInput("one", "Mara leaves.")
	if _, _, err := PublishLocked(dir, different); !errors.Is(err, ErrConflict) {
		t.Fatalf("same task different payload: %v", err)
	}
	different.SubmissionKey = "different-key"
	if _, _, err := PublishLocked(dir, different); !errors.Is(err, ErrConflict) {
		t.Fatalf("same task different key/payload: %v", err)
	}
	input.SourceSignature = "new-source"
	if _, _, err := PublishLocked(dir, input); !errors.Is(err, ErrConflict) {
		t.Fatalf("same task changed inputs: %v", err)
	}
}

func TestCandidateAlternativesRequireExactSelectionAndPreserveAncestry(t *testing.T) {
	dir := t.TempDir()
	first := publishStorage(t, dir, storageInput("one", "Mara arrives."))
	before, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(Path)))
	if err != nil {
		t.Fatal(err)
	}
	second := publishStorage(t, dir, storageInput("two", "Mara waits."))
	if second.ParentID != first.ID {
		t.Fatalf("alternative parent: %s", second.ParentID)
	}
	records, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	effective, revision, found, err := EffectiveState(records, nil, first.LogicalKey)
	if err != nil || !found || effective.ID != first.ID || revision != "" {
		t.Fatalf("implicit effective proposal: %#v %q %v %v", effective, revision, found, err)
	}
	for _, values := range [][3]string{{"wrong-previous", "", second.PayloadHash}, {first.ID, "wrong-revision", second.PayloadHash}, {first.ID, "", first.PayloadHash + "bad"}} {
		if _, err := SelectLocked(dir, second.ID, values[0], values[1], values[2], ""); !errors.Is(err, ErrConflict) {
			t.Fatalf("selection CAS bypass: %v", err)
		}
	}
	selection, err := SelectLocked(dir, second.ID, first.ID, "", second.PayloadHash, "Choose the alternative.")
	if err != nil {
		t.Fatal(err)
	}
	if !validateID(selection.ID, "selection-") || selection.PreviousCandidateID != first.ID || selection.ParentRevision != "" {
		t.Fatalf("selection: %#v", selection)
	}
	selections, err := LoadSelections(dir)
	if err != nil {
		t.Fatal(err)
	}
	effective, revision, found, err = EffectiveState(records, selections, first.LogicalKey)
	if err != nil || !found || effective.ID != second.ID || revision != selection.ID {
		t.Fatalf("explicit effective proposal: %#v %q %v", effective, revision, err)
	}
	third := publishStorage(t, dir, storageInput("three", "Mara returns."))
	if third.ParentID != second.ID {
		t.Fatalf("parent must follow effective proposal: %s", third.ParentID)
	}
	last, err := SelectLocked(dir, first.ID, second.ID, selection.ID, first.PayloadHash, "Restore original.")
	if err != nil || last.ParentRevision != selection.ID {
		t.Fatalf("second selection: %#v %v", last, err)
	}
	if _, err := SelectLocked(dir, third.ID, second.ID, selection.ID, third.PayloadHash, "stale"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale selection accepted: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(Path)))
	if err != nil || !bytes.HasPrefix(after, before) {
		t.Fatalf("publication rewrote accepted history: %v", err)
	}
	if err := Validate(dir); err != nil {
		t.Fatal(err)
	}
}

func TestCandidatePublicationAndSelectionFailurePreserveCanonicalBytes(t *testing.T) {
	dir := t.TempDir()
	first := publishStorage(t, dir, storageInput("one", "Original."))
	second := publishStorage(t, dir, storageInput("two", "Alternative."))
	selection, err := SelectLocked(dir, second.ID, first.ID, "", second.PayloadHash, "Choose.")
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{Path, SelectionsPath}
	before := map[string][]byte{}
	for _, path := range paths {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		before[path] = data
	}
	originalRename := renameJournal
	renameJournal = func(string, string) error { return errors.New("injected rename failure") }
	t.Cleanup(func() { renameJournal = originalRename })
	if _, _, err := PublishLocked(dir, storageInput("three", "New.")); err == nil {
		t.Fatal("publish ignored rename failure")
	}
	if _, err := SelectLocked(dir, first.ID, second.ID, selection.ID, first.PayloadHash, "Restore."); err == nil {
		t.Fatal("select ignored rename failure")
	}
	for _, path := range paths {
		after, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil || !bytes.Equal(before[path], after) {
			t.Fatalf("failed append changed %s: %v", path, err)
		}
		entries, err := os.ReadDir(filepath.Dir(filepath.Join(dir, filepath.FromSlash(path))))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".candidate-") {
				t.Fatal("failed append left temporary file")
			}
		}
	}
	if err := Validate(dir); err != nil {
		t.Fatalf("failed append damaged journals: %v", err)
	}
}

func TestCandidateRejectsMalformedOrOversizedInputsWithoutJournalWrites(t *testing.T) {
	for _, change := range []string{"payload-duplicate", "contract-duplicate", "payload-array", "payload-mismatch", "citation-mismatch", "empty-citation", "unknown-kind", "scope-mismatch", "invalid-provenance", "oversized-submission", "invalid-utf8"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			input := storageInput("one", "Original.")
			switch change {
			case "payload-duplicate":
				input.Payload = json.RawMessage(`{"a":1,"a":2}`)
			case "contract-duplicate":
				input.Contract = json.RawMessage(`{"a":1,"\u0061":2}`)
			case "payload-array":
				input.Payload = json.RawMessage(`[]`)
			case "payload-mismatch":
				input.Submission = `{"citations":[]}`
			case "citation-mismatch":
				input.Citations[0].SourceRevisionID = "other-source"
			case "empty-citation":
				input.Citations[0].ParagraphRevisionID = ""
			case "unknown-kind":
				input.Kind = "agent-invented-kind"
			case "scope-mismatch":
				input.LogicalKey = "chapter-summary:ch-other"
			case "invalid-provenance":
				input.Provenance = json.RawMessage(`null`)
			case "oversized-submission":
				input.Submission = strings.Repeat(" ", MaxSubmissionBytes+1)
			case "invalid-utf8":
				input.RunID = string([]byte{0xff})
			}
			if _, _, err := PublishLocked(dir, input); err == nil {
				t.Fatal("invalid candidate accepted")
			}
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(Path))); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("invalid input wrote journal: %v", err)
			}
		})
	}
}

func TestCandidateAndSelectionReplayRejectsCorruptHistory(t *testing.T) {
	for _, change := range []string{"version", "id", "payload-hash", "submission-hash", "parent", "duplicate-task", "duplicate-key", "case-alias", "selection-version", "selection-parent", "selection-hash", "selection-previous"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			first := publishStorage(t, dir, storageInput("one", "Original."))
			second := publishStorage(t, dir, storageInput("two", "Alternative."))
			selection, err := SelectLocked(dir, second.ID, first.ID, "", second.PayloadHash, "Choose.")
			if err != nil {
				t.Fatal(err)
			}
			path := Path
			var data []byte
			if strings.HasPrefix(change, "selection-") {
				path = SelectionsPath
				switch change {
				case "selection-version":
					selection.Version = "future-version"
				case "selection-parent":
					selection.ParentRevision = "missing"
				case "selection-hash":
					selection.BaseHash = first.PayloadHash
				case "selection-previous":
					selection.PreviousCandidateID = second.ID
				}
				data, _ = json.Marshal(selection)
			} else {
				switch change {
				case "version":
					first.Version = "future-version"
				case "id":
					first.ID = "candidate-agent-assigned"
				case "payload-hash":
					first.PayloadHash = second.PayloadHash
				case "submission-hash":
					first.SubmissionHash = "sha256:bad"
				case "parent":
					first.ParentID = second.ID
				case "duplicate-task":
					second.TaskID = first.TaskID
				}
				data, _ = json.Marshal(first)
				other, _ := json.Marshal(second)
				data = append(append(data, '\n'), other...)
				if change == "duplicate-key" {
					data = append([]byte(`{"version":"`+Version+`",`), data[1:]...)
				}
				if change == "case-alias" {
					data = bytes.Replace(data, []byte(`"version":`), []byte(`"Version":`), 1)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(path)), append(data, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := Validate(dir); !errors.Is(err, ErrInvalidJournal) {
				t.Fatalf("corrupt history accepted: %v", err)
			}
		})
	}
}

func TestHashPayloadCanonicalizesObjectsAndRejectsAmbiguousJSON(t *testing.T) {
	canonical, first, err := HashPayload(json.RawMessage(`{"b":"two","a":"one"}`))
	if err != nil || string(canonical) != `{"a":"one","b":"two"}` {
		t.Fatalf("canonical: %s %v", canonical, err)
	}
	_, second, err := HashPayload(json.RawMessage(" { \"a\": \"one\", \"b\": \"two\" }\n"))
	if err != nil || second != first {
		t.Fatalf("hash changed with object order: %q %q %v", first, second, err)
	}
	for _, raw := range []string{`{"a":1,"a":2}`, `{"a":1,"\u0061":2}`, `{} {}`, `null`, `[]`, strings.Repeat("{\"x\":", 66) + `{}` + strings.Repeat("}", 66)} {
		if _, _, err := HashPayload(json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted ambiguous/unsupported JSON: %q", raw)
		}
	}
}

func TestCandidatePreservesFullExecutorProvenanceWithinSubmissionBudget(t *testing.T) {
	input := storageInput("large-provenance", "Original.")
	var payload map[string]any
	if err := json.Unmarshal(input.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	fields := map[string]any{}
	for _, field := range []string{"host", "name", "version", "model"} {
		fields[field] = strings.Repeat("x", 16*1024)
	}
	payload["executor"] = fields
	input.Payload, _ = json.Marshal(payload)
	input.Provenance, _ = json.Marshal(fields)
	input.Submission = string(input.Payload)
	record := publishStorage(t, t.TempDir(), input)
	if !bytes.Equal(record.Provenance, input.Provenance) {
		t.Fatal("publication changed full accepted executor provenance")
	}
}

func TestCandidateJournalsRefuseSymbolicLinkPaths(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "model")); err != nil {
		t.Skipf("symbolic link creation unavailable: %v", err)
	}
	if _, _, err := PublishLocked(dir, storageInput("one", "Original.")); err == nil {
		t.Fatal("published through a symbolic link")
	}
	if err := Validate(dir); !errors.Is(err, ErrInvalidJournal) {
		t.Fatalf("read accepted symbolic canonical path: %v", err)
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("candidate write escaped project: %v %v", entries, err)
	}
}
