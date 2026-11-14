package legacyanalysis_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/legacyanalysis"
)

// Historical journals can contain interrupted batches after their last committed
// snapshot. Moving the reader must not make those records effective.
func TestReadersRetainLatestCommittedSnapshot(t *testing.T) {
	tests := []struct {
		name, journal string
		read          func(string) (int, string, error)
	}{
		{"identities", `
{"record_type":"character_identity","character_id":"char-old","canonical_name":"Old"}
{"record_type":"character_identities_snapshot","identity_count":1,"run_id":"run-old"}
{"record_type":"future_record"}
{"record_type":"character_identity","character_id":"char-current","canonical_name":"Current"}
{"record_type":"character_identities_snapshot","identity_count":1,"run_id":"run-current"}
{"record_type":"character_identity","character_id":"char-interrupted","canonical_name":"Uncommitted"}
`, func(path string) (int, string, error) {
			records, snapshot, err := legacyanalysis.ReadLatestCharacterIdentities(path)
			if err != nil || snapshot == nil {
				return len(records), "", err
			}
			if len(records) != 1 || records[0].CharacterID != "char-current" {
				t.Fatalf("wrong effective identities: %+v", records)
			}
			return len(records), snapshot.RunID, nil
		}},
		{"roles", `
{"record_type":"character_role","character_id":"char-old","classification":"minor"}
{"record_type":"character_roles_snapshot","role_count":1,"run_id":"run-old"}
{"record_type":"future_record"}
{"record_type":"character_role","character_id":"char-current","classification":"principal"}
{"record_type":"character_roles_snapshot","role_count":1,"run_id":"run-current"}
{"record_type":"character_role","character_id":"char-interrupted","classification":"uncertain"}
`, func(path string) (int, string, error) {
			records, snapshot, err := legacyanalysis.ReadLatestCharacterRoles(path)
			if err != nil || snapshot == nil {
				return len(records), "", err
			}
			if len(records) != 1 || records[0].CharacterID != "char-current" || records[0].Classification != legacyanalysis.CharacterClassificationPrincipal {
				t.Fatalf("wrong effective roles: %+v", records)
			}
			return len(records), snapshot.RunID, nil
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "records.jsonl")
			if err := os.WriteFile(path, []byte(tc.journal), 0600); err != nil {
				t.Fatal(err)
			}
			count, runID, err := tc.read(path)
			if err != nil || count != 1 || runID != "run-current" {
				t.Fatalf("snapshot count=%d run=%q err=%v", count, runID, err)
			}
		})
	}
}

func TestReadersRejectMalformedAndCountMismatchedSnapshots(t *testing.T) {
	for _, kind := range []string{"identities", "roles"} {
		t.Run(kind, func(t *testing.T) {
			read := func(path string) error {
				if kind == "identities" {
					_, _, err := legacyanalysis.ReadLatestCharacterIdentities(path)
					return err
				}
				_, _, err := legacyanalysis.ReadLatestCharacterRoles(path)
				return err
			}
			path := filepath.Join(t.TempDir(), "records.jsonl")
			if err := read(path); err != nil {
				t.Fatalf("missing historical file: %v", err)
			}
			mismatch := `{"record_type":"character_roles_snapshot","role_count":1}`
			if kind == "identities" {
				mismatch = `{"record_type":"character_identities_snapshot","identity_count":1}`
			}
			for _, tc := range []struct{ content, want string }{{"{invalid", "malformed json"}, {mismatch, "mismatch"}} {
				if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
					t.Fatal(err)
				}
				if err := read(path); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("read %q: %v; want %q", tc.content, err, tc.want)
				}
			}
		})
	}
}
