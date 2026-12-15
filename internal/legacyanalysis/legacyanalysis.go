// Package legacyanalysis reads historical analysis artifacts without executing inference.
package legacyanalysis

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
)

type SceneCardRecord struct {
	RecordType   string   `json:"record_type"` // "scene_card"
	SceneID      string   `json:"scene_id"`
	Title        string   `json:"title"`
	Summary      string   `json:"summary"`
	POV          []string `json:"pov,omitempty"`
	Themes       []string `json:"themes,omitempty"`
	Entities     []string `json:"entities,omitempty"`
	Participants []string `json:"participants,omitempty"`
	Locations    []string `json:"locations,omitempty"`
	Unresolved   []string `json:"unresolved,omitempty"`
	// Evidence is a derived list of cited paragraph IDs for the index and legacy callers.
	// Scene card JSON keeps citations beside their claims instead.
	Evidence     []string               `json:"-"`
	Claims       []SceneClaim           `json:"claims,omitempty"`
	Generation   SceneCardGeneration    `json:"generation"`
	Verification *SceneCardVerification `json:"verification,omitempty"`
	Recovery     *SceneCardRecovery     `json:"recovery,omitempty"`
	Status       string                 `json:"status"` // "generated"
}

type SceneClaim struct {
	Statement string   `json:"statement"`
	Evidence  []string `json:"evidence"`
}

type SceneCardRecovery struct {
	Policy   string `json:"policy"`
	Action   string `json:"action"`
	Attempts int    `json:"attempts"`
	Reason   string `json:"reason,omitempty"`
}

type SceneCardGeneration struct {
	RunID         string `json:"run_id"`
	Model         string `json:"model"`
	PromptVersion string `json:"prompt_version"`
}

type SceneCardVerification struct {
	RunID                  string               `json:"run_id"`
	Model                  string               `json:"model"`
	PromptVersion          string               `json:"prompt_version"`
	VerifiedAt             string               `json:"verified_at"`
	Supported              bool                 `json:"supported"`
	SupportLevel           string               `json:"support_level"`
	EpistemicType          string               `json:"epistemic_type"`
	Overstatement          string               `json:"overstatement,omitempty"`
	MissingCounterevidence bool                 `json:"missing_counterevidence"`
	ClaimDecisions         []SceneClaimDecision `json:"claim_decisions,omitempty"`
	ConsistencyProbability float64              `json:"consistency_probability,omitempty"`
	NeedsReview            bool                 `json:"needs_review,omitempty"`
	DecisionStatus         string               `json:"decision_status,omitempty"`
}

type SceneClaimDecision struct {
	Statement                string   `json:"statement"`
	Evidence                 []string `json:"evidence"`
	SupportProbability       float64  `json:"support_probability"`
	UnsupportedProbability   float64  `json:"unsupported_probability"`
	OverstatementProbability float64  `json:"overstatement_probability"`
	Model                    string   `json:"model,omitempty"`
}

type SceneCardRecoveryEvent struct {
	SceneID   string `json:"scene_id"`
	ChapterID string `json:"chapter_id"`
	Action    string `json:"action"`
	Attempts  int    `json:"attempts"`
	Reason    string `json:"reason,omitempty"`
}

type SummaryRecord struct {
	RecordType           string                `json:"record_type"` // "chapter_summary" or "book_summary"
	ChapterID            string                `json:"chapter_id,omitempty"`
	ChapterTitle         string                `json:"chapter_title,omitempty"`
	Summary              string                `json:"summary"`
	Themes               []string              `json:"themes,omitempty"`
	Unresolved           []string              `json:"unresolved,omitempty"`
	Evidence             []string              `json:"evidence"`
	SourceRecords        []string              `json:"source_records,omitempty"`
	CharacterFinalStates []CharacterFinalState `json:"character_final_states,omitempty"`
	Generation           SummaryGeneration     `json:"generation"`
	Status               string                `json:"status"`
}

type SummaryGeneration struct {
	RunID              string `json:"run_id"`
	Model              string `json:"model"`
	PromptVersion      string `json:"prompt_version"`
	GeneratedAt        string `json:"generated_at"`
	CharacterRolesHash string `json:"character_roles_hash,omitempty"`
}

type CharacterFinalState struct {
	CharacterID string `json:"character_id"`
	State       string `json:"state"`
}

type CharacterIdentityRecord struct {
	RecordType      string                      `json:"record_type"`
	CharacterID     string                      `json:"character_id"`
	SourceEntityIDs []string                    `json:"source_entity_ids"`
	CanonicalName   string                      `json:"canonical_name"`
	Aliases         []string                    `json:"aliases,omitempty"`
	Variants        []CharacterVariantRecord    `json:"variants,omitempty"`
	Generation      CharacterIdentityGeneration `json:"generation"`
	Status          string                      `json:"status"`
}

type CharacterVariantRecord struct {
	Type           string   `json:"type"`
	Value          string   `json:"value"`
	SourceEntityID string   `json:"source_entity_id,omitempty"`
	Evidence       []string `json:"evidence,omitempty"`
	Reason         string   `json:"reason,omitempty"`
}

type CharacterIdentityGeneration struct {
	RunID         string `json:"run_id"`
	Model         string `json:"model"`
	PromptVersion string `json:"prompt_version"`
	GeneratedAt   string `json:"generated_at"`
}

type CharacterIdentitiesSnapshotRecord struct {
	RecordType        string   `json:"record_type"`
	RunID             string   `json:"run_id"`
	IdentityCount     int      `json:"identity_count"`
	SourceEntityCount int      `json:"source_entity_count"`
	SourceEntityIDs   []string `json:"source_entity_ids"`
	InputHash         string   `json:"input_hash"`
	ArtifactHash      string   `json:"artifact_hash"`
	Model             string   `json:"model"`
	PromptVersion     string   `json:"prompt_version"`
	CommittedAt       string   `json:"committed_at"`
}

type CharacterRoleRecord struct {
	RecordType                  string                  `json:"record_type"`
	CharacterID                 string                  `json:"character_id"`
	SourceEntityIDs             []string                `json:"source_entity_ids"`
	CanonicalName               string                  `json:"canonical_name"`
	Aliases                     []string                `json:"aliases,omitempty"`
	Classification              string                  `json:"classification"`
	ClassificationProbabilities map[string]float64      `json:"classification_probabilities,omitempty"`
	Role                        string                  `json:"role,omitempty"`
	FunctionProbabilities       map[string]float64      `json:"function_probabilities,omitempty"`
	Confidence                  float64                 `json:"confidence"`
	Evidence                    []CharacterRoleEvidence `json:"evidence,omitempty"`
	Generation                  CharacterRoleGeneration `json:"generation"`
	Status                      string                  `json:"status"`
}

type CharacterRoleEvidence struct {
	SceneID string `json:"scene_id"`
	Reason  string `json:"reason,omitempty"`
}

type CharacterRoleGeneration struct {
	RunID         string `json:"run_id"`
	Model         string `json:"model"`
	PromptVersion string `json:"prompt_version"`
	GeneratedAt   string `json:"generated_at"`
}

type CharacterRolesSnapshotRecord struct {
	RecordType    string `json:"record_type"`
	RunID         string `json:"run_id"`
	RoleCount     int    `json:"role_count"`
	InputHash     string `json:"input_hash"`
	ArtifactHash  string `json:"artifact_hash"`
	Model         string `json:"model"`
	PromptVersion string `json:"prompt_version"`
	CommittedAt   string `json:"committed_at"`
}

const (
	SceneCardStatusSkipped                 = "skipped"
	CharacterVariantAlias                  = "alias"
	CharacterVariantPossibleTypo           = "possible_typo"
	CharacterVariantNameChange             = "name_change"
	CharacterVariantUncertain              = "uncertain"
	CharacterClassificationPrincipal       = "principal"
	CharacterClassificationMajorSupporting = "major_supporting"
	CharacterClassificationSupporting      = "supporting"
	CharacterClassificationMinor           = "minor"
	CharacterClassificationUncertain       = "uncertain"
)

func ReadLatestCharacterIdentities(path string) ([]CharacterIdentityRecord, *CharacterIdentitiesSnapshotRecord, error) {
	if err := pathpolicy.CheckPath(path); err != nil {
		return nil, nil, err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read character identities: %w", err)
	}
	defer f.Close()
	var pending, latest []CharacterIdentityRecord
	var snapOut *CharacterIdentitiesSnapshotRecord
	sc := bufioScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var typ struct {
			RecordType string `json:"record_type"`
		}
		if err := json.Unmarshal([]byte(line), &typ); err != nil {
			return nil, nil, fmt.Errorf("read character identities: malformed json: %w", err)
		}
		switch typ.RecordType {
		case "character_identity":
			var r CharacterIdentityRecord
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				return nil, nil, err
			}
			pending = append(pending, r)
		case "character_identities_snapshot":
			var s CharacterIdentitiesSnapshotRecord
			if err := json.Unmarshal([]byte(line), &s); err != nil {
				return nil, nil, err
			}
			if s.IdentityCount != len(pending) {
				return nil, nil, fmt.Errorf("read character identities: snapshot identity_count mismatch: declared %d, pending %d", s.IdentityCount, len(pending))
			}
			latest = append([]CharacterIdentityRecord(nil), pending...)
			cp := s
			snapOut = &cp
			pending = nil
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	return latest, snapOut, nil
}

func ReadEffectiveCharacterIdentities(p *project.Project) ([]CharacterIdentityRecord, *CharacterIdentitiesSnapshotRecord, error) {
	records, snapshot, err := ReadLatestCharacterIdentities(p.Path(filepath.Join(project.ModelDir, "character_identities.jsonl")))
	if err != nil || snapshot == nil {
		return records, snapshot, err
	}
	base, err := json.Marshal(records)
	if err != nil {
		return nil, nil, err
	}
	hash, err := reviewlog.Hash(base)
	if err != nil {
		return nil, nil, err
	}
	events, err := reviewlog.Load(p.Path(filepath.Join(project.ReviewsDir, "decisions.jsonl")))
	if err != nil {
		return nil, nil, err
	}
	state, err := reviewlog.Resolve(events, "character_identities", hash)
	if err != nil {
		return nil, nil, err
	}
	if state.Stale || state.LastEvent == nil {
		return records, snapshot, nil
	}
	// A saved draft is visible to the author but has not been accepted as
	// downstream compile input. Continue from the generated snapshot.
	if state.Status == "draft" {
		return records, snapshot, nil
	}
	if state.Status == "rejected" || state.Status == "superseded" {
		return nil, nil, fmt.Errorf("character identities were %s in author review", state.Status)
	}
	if len(state.Replacement) > 0 {
		if err := json.Unmarshal(state.Replacement, &records); err != nil {
			return nil, nil, fmt.Errorf("read reviewed character identities: %w", err)
		}
	}
	if state.Status == "accepted" {
		for i := range records {
			records[i].Status = state.Status
		}
	}
	return records, snapshot, nil
}

func ReadLatestCharacterRoles(path string) ([]CharacterRoleRecord, *CharacterRolesSnapshotRecord, error) {
	if err := pathpolicy.CheckPath(path); err != nil {
		return nil, nil, err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read character roles: %w", err)
	}
	defer f.Close()

	var pending []CharacterRoleRecord
	var latest []CharacterRoleRecord
	var latestSnapshot *CharacterRolesSnapshotRecord
	sc := bufioScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var typed struct {
			RecordType string `json:"record_type"`
		}
		if err := json.Unmarshal([]byte(line), &typed); err != nil {
			return nil, nil, fmt.Errorf("read character roles: malformed json: %w", err)
		}
		switch typed.RecordType {
		case "character_role":
			var rec CharacterRoleRecord
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				return nil, nil, fmt.Errorf("read character roles: malformed character_role: %w", err)
			}
			pending = append(pending, rec)
		case "character_roles_snapshot":
			var snap CharacterRolesSnapshotRecord
			if err := json.Unmarshal([]byte(line), &snap); err != nil {
				return nil, nil, fmt.Errorf("read character roles: malformed character_roles_snapshot: %w", err)
			}
			if snap.RoleCount != len(pending) {
				return nil, nil, fmt.Errorf("read character roles: character_roles_snapshot role_count mismatch: declared %d, pending %d", snap.RoleCount, len(pending))
			}
			latest = append([]CharacterRoleRecord(nil), pending...)
			snapCopy := snap
			latestSnapshot = &snapCopy
			pending = nil
		default:
			// Ignore unknown records for forward compatibility.
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, fmt.Errorf("read character roles: %w", err)
	}
	return latest, latestSnapshot, nil
}

func bufioScanner(f *os.File) *bufio.Scanner {
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	return sc
}
