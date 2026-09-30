package compiler_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/compiler"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
)

func TestReadEffectiveCharacterIdentitiesUsesOnlyAcceptedEdit(t *testing.T) {
	p, err := project.Init(t.TempDir(), project.InitOptions{Title: "Review test"})
	if err != nil {
		t.Fatal(err)
	}
	base := compiler.CharacterIdentityRecord{RecordType: "character_identity", CharacterID: "char-1", SourceEntityIDs: []string{"e-1"}, CanonicalName: "Mara", Status: "generated"}
	snapshot := compiler.CharacterIdentitiesSnapshotRecord{RecordType: "character_identities_snapshot", IdentityCount: 1}
	identityPath := p.Path(filepath.Join(project.ModelDir, "character_identities.jsonl"))
	writeJSONLLinesForReview(t, identityPath, base, snapshot)

	baseRaw, _ := json.Marshal([]compiler.CharacterIdentityRecord{base})
	hash, err := reviewlog.Hash(baseRaw)
	if err != nil {
		t.Fatal(err)
	}
	edit := base
	edit.CanonicalName = "Maria"
	editRaw, _ := json.Marshal([]compiler.CharacterIdentityRecord{edit})
	draft := reviewlog.Event{Version: 1, EventID: "r-1", Target: "character_identities", BaseHash: hash, Action: "draft", Replacement: editRaw, Timestamp: "2026-01-02T00:00:00Z"}
	journalPath := p.Path(filepath.Join(project.ReviewsDir, "decisions.jsonl"))
	writeJSONLLinesForReview(t, journalPath, draft)

	records, _, err := compiler.ReadEffectiveCharacterIdentities(p)
	if err != nil || len(records) != 1 || records[0].CanonicalName != "Mara" {
		t.Fatalf("draft identities = %#v, %v; want generated base", records, err)
	}
	accept := reviewlog.Event{Version: 1, EventID: "r-2", Target: "character_identities", BaseHash: hash, ParentRevision: "r-1", Action: "accept", Timestamp: "2026-01-02T00:01:00Z"}
	writeJSONLLinesForReview(t, journalPath, draft, accept)
	records, _, err = compiler.ReadEffectiveCharacterIdentities(p)
	if err != nil || len(records) != 1 || records[0].CanonicalName != "Maria" || records[0].Status != "accepted" {
		t.Fatalf("accepted identities = %#v, %v", records, err)
	}
	generated, _, err := compiler.ReadLatestCharacterIdentities(identityPath)
	if err != nil || generated[0].CanonicalName != "Mara" {
		t.Fatalf("generated base changed = %#v, %v", generated, err)
	}
}

func writeJSONLLinesForReview(t *testing.T, path string, values ...any) {
	t.Helper()
	var data []byte
	for _, value := range values {
		line, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, line...)
		data = append(data, '\n')
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
