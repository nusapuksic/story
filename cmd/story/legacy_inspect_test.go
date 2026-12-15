package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/legacyanalysis"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/store"
)

func TestLegacyInspectionAndStatusRetainCommittedRecords(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{Title: "Legacy inspection"})
	if err != nil {
		t.Fatal(err)
	}
	identity := legacyanalysis.CharacterIdentityRecord{
		RecordType: "character_identity", CharacterID: "char-mara", CanonicalName: "Mara",
		SourceEntityIDs: []string{"ent-mara"}, Status: "generated",
		Variants: []legacyanalysis.CharacterVariantRecord{{Type: "possible_typo", Value: "Maar", Reason: "Historical suggestion"}},
	}
	role := legacyanalysis.CharacterRoleRecord{
		RecordType: "character_role", CharacterID: identity.CharacterID, CanonicalName: identity.CanonicalName,
		SourceEntityIDs: identity.SourceEntityIDs, Classification: legacyanalysis.CharacterClassificationPrincipal,
		Role: "protagonist", Status: "generated",
	}
	writeJournal := func(name string, records ...any) {
		t.Helper()
		file, err := os.Create(p.Path(filepath.Join(project.ModelDir, name)))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		for _, record := range records {
			if err := json.NewEncoder(file).Encode(record); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeJournal("character_identities.jsonl", identity,
		legacyanalysis.CharacterIdentitiesSnapshotRecord{RecordType: "character_identities_snapshot", RunID: "run-legacy", IdentityCount: 1},
		legacyanalysis.CharacterIdentityRecord{RecordType: "character_identity", CharacterID: "char-interrupted", CanonicalName: "Uncommitted"})
	writeJournal("character_roles.jsonl", role,
		legacyanalysis.CharacterRolesSnapshotRecord{RecordType: "character_roles_snapshot", RunID: "run-legacy", RoleCount: 1},
		legacyanalysis.CharacterRoleRecord{RecordType: "character_role", CharacterID: "char-interrupted", CanonicalName: "Uncommitted"})
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"character-identities", "character-roles", "principals"} {
		data, err := phase4CLI(t, p.Dir, "inspect", kind)
		if err != nil {
			t.Fatalf("inspect %s: %v", kind, err)
		}
		var result struct {
			Records []struct {
				CharacterID string `json:"character_id"`
			} `json:"records"`
		}
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Records) != 1 || result.Records[0].CharacterID != identity.CharacterID {
			t.Fatalf("inspect %s lost committed snapshot: %s", kind, data)
		}
	}
	data, err := phase4CLI(t, p.Dir, "inspect", "name-variants")
	if err != nil || !strings.Contains(string(data), "Maar") {
		t.Fatalf("historical variants: %s %v", data, err)
	}
	data, err = phase4CLI(t, p.Dir, "compile", "status")
	if err != nil {
		t.Fatal(err)
	}
	var counts map[string]json.RawMessage
	if err := json.Unmarshal(data, &counts); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"character_identities", "character_roles", "principal_characters"} {
		if string(counts[key]) != "1" {
			t.Fatalf("legacy %s count: %s", key, data)
		}
	}
	data, err = phase4CLI(t, p.Dir, "compile", "status", "--json=false")
	if err != nil || !strings.Contains(string(data), "Legacy analysis artifacts") || !strings.Contains(string(data), "story analysis list") || !strings.Contains(string(data), "story tasks status <run-id>") {
		t.Fatalf("status provenance guidance: %s %v", data, err)
	}
	// A broken role journal must be reported rather than overwritten by the
	// successful identity read immediately following it in compile status.
	if err := os.WriteFile(p.Path("model/character_roles.jsonl"), []byte("{invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := phase4CLI(t, p.Dir, "compile", "status"); err == nil || !strings.Contains(err.Error(), "character roles") {
		t.Fatalf("status ignored invalid role records: %v", err)
	}
}
