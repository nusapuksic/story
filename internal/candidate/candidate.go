// Package candidate owns immutable generated alternatives and explicit proposal
// selections. Callers validate host task contracts before publication. Canonical
// journals, rather than a database projection, remain the authority.
package candidate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nusapuksic/story/internal/ids"
	"github.com/oklog/ulid/v2"
)

const (
	Version            = "story-candidate-v1"
	SelectionVersion   = "story-selection-v1"
	Path               = "model/analysis-candidates.jsonl"
	SelectionsPath     = "reviews/analysis-selections.jsonl"
	MaxRecordBytes     = 32 * 1024 * 1024
	MaxSubmissionBytes = 256 * 1024
	MaxContractBytes   = 31 * 1024 * 1024
	// Provenance is bounded by its containing accepted host submission. Do not
	// impose a smaller publication limit than the task result schema permits.
	MaxProvenanceBytes = MaxSubmissionBytes
)

var (
	ErrConflict       = errors.New("candidate publication or selection conflict")
	ErrInvalidJournal = errors.New("invalid candidate journal")
	ErrNotFound       = errors.New("candidate not found")
)

type Citation struct {
	ParagraphID         string `json:"paragraph_id"`
	ParagraphRevisionID string `json:"paragraph_revision_id"`
	SourceRevisionID    string `json:"source_revision_id"`
}

type Input struct {
	LogicalKey         string
	Kind               string
	ChapterID          string
	ParentID           string
	RunID              string
	TaskID             string
	TaskSignature      string
	SourceSignature    string
	ContextSignature   string
	SelectionSignature string
	ContractVersion    string
	InstructionVersion string
	SubmissionKey      string
	Submission         string
	Contract           json.RawMessage
	Payload            json.RawMessage
	Citations          []Citation
	Provenance         json.RawMessage
}

type Record struct {
	Version            string          `json:"version"`
	ID                 string          `json:"id"`
	LogicalKey         string          `json:"logical_key"`
	Kind               string          `json:"kind"`
	ChapterID          string          `json:"chapter_id,omitempty"`
	ParentID           string          `json:"parent_id,omitempty"`
	RunID              string          `json:"run_id"`
	TaskID             string          `json:"task_id"`
	TaskSignature      string          `json:"task_signature"`
	SourceSignature    string          `json:"source_signature"`
	ContextSignature   string          `json:"context_signature,omitempty"`
	SelectionSignature string          `json:"selection_signature,omitempty"`
	ContractVersion    string          `json:"contract_version"`
	InstructionVersion string          `json:"instruction_version"`
	PayloadHash        string          `json:"payload_hash"`
	SubmissionKey      string          `json:"submission_key"`
	SubmissionHash     string          `json:"submission_hash"`
	CreatedAt          string          `json:"created_at"`
	Contract           json.RawMessage `json:"contract"`
	Payload            json.RawMessage `json:"payload"`
	Submission         string          `json:"submission"`
	Citations          []Citation      `json:"citations"`
	Provenance         json.RawMessage `json:"provenance,omitempty"`
}

type Selection struct {
	Version             string `json:"version"`
	ID                  string `json:"id"`
	LogicalKey          string `json:"logical_key"`
	CandidateID         string `json:"candidate_id"`
	BaseHash            string `json:"base_hash"`
	PreviousCandidateID string `json:"previous_candidate_id"`
	ParentRevision      string `json:"parent_revision,omitempty"`
	CreatedAt           string `json:"created_at"`
	Note                string `json:"note,omitempty"`
}

// HashPayload returns sorted-key JSON and its code-owned content hash. Duplicate
// keys, invalid UTF-8, multiple values, and excessively nested JSON are errors.
func HashPayload(raw json.RawMessage) (json.RawMessage, string, error) {
	canonical, err := canonicalObject(raw, MaxSubmissionBytes)
	if err != nil {
		return nil, "", err
	}
	return canonical, hash(canonical), nil
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func recordInput(record Record) Input {
	return Input{LogicalKey: record.LogicalKey, Kind: record.Kind, ChapterID: record.ChapterID, ParentID: record.ParentID, RunID: record.RunID, TaskID: record.TaskID, TaskSignature: record.TaskSignature, SourceSignature: record.SourceSignature, ContextSignature: record.ContextSignature, SelectionSignature: record.SelectionSignature, ContractVersion: record.ContractVersion, InstructionVersion: record.InstructionVersion, SubmissionKey: record.SubmissionKey, Submission: record.Submission, Contract: record.Contract, Payload: record.Payload, Citations: record.Citations, Provenance: record.Provenance}
}

func prepare(input Input) (Input, error) {
	for label, value := range map[string]string{"logical key": input.LogicalKey, "kind": input.Kind, "run ID": input.RunID, "task ID": input.TaskID, "task signature": input.TaskSignature, "source signature": input.SourceSignature, "contract version": input.ContractVersion, "instruction version": input.InstructionVersion, "submission key": input.SubmissionKey} {
		if strings.TrimSpace(value) == "" || len(value) > 8192 || !utf8.ValidString(value) {
			return Input{}, fmt.Errorf("candidate %s is missing or oversized", label)
		}
	}
	for _, value := range []string{input.ParentID, input.ChapterID, input.ContextSignature, input.SelectionSignature} {
		if !utf8.ValidString(value) {
			return Input{}, errors.New("candidate metadata must be valid UTF-8")
		}
	}
	if len(input.SubmissionKey) > 256 || len(input.ParentID) > 256 || len(input.ChapterID) > 8192 || len(input.ContextSignature) > 8192 || len(input.SelectionSignature) > 8192 {
		return Input{}, errors.New("candidate input metadata exceeds its byte limit")
	}
	switch input.Kind {
	case "scene-analysis", "chapter-summary", "character-map", "role-analysis", "semantic-review":
		if input.ChapterID == "" || input.LogicalKey != input.Kind+":"+input.ChapterID {
			return Input{}, errors.New("chapter candidate logical key does not match its scope")
		}
	case "book-summary":
		if input.ChapterID != "" || input.LogicalKey != "book-summary:book" {
			return Input{}, errors.New("book candidate logical key does not match its scope")
		}
	default:
		return Input{}, fmt.Errorf("unsupported candidate kind %q", input.Kind)
	}
	var err error
	input.Contract, err = canonicalObject(input.Contract, MaxContractBytes)
	if err != nil {
		return Input{}, fmt.Errorf("candidate contract: %w", err)
	}
	input.Payload, _, err = HashPayload(input.Payload)
	if err != nil {
		return Input{}, fmt.Errorf("candidate payload: %w", err)
	}
	submission, _, err := HashPayload(json.RawMessage(input.Submission))
	if err != nil {
		return Input{}, fmt.Errorf("candidate original submission: %w", err)
	}
	if !bytes.Equal(input.Payload, submission) {
		return Input{}, errors.New("candidate payload differs from its original submission")
	}
	if len(input.Provenance) != 0 {
		input.Provenance, err = canonicalObject(input.Provenance, MaxProvenanceBytes)
		if err != nil {
			return Input{}, fmt.Errorf("candidate provenance: %w", err)
		}
	}
	if len(input.Citations) > 4096 {
		return Input{}, errors.New("candidate has too many citations")
	}
	seen := map[string]bool{}
	for _, ref := range input.Citations {
		if strings.TrimSpace(ref.ParagraphID) == "" || strings.TrimSpace(ref.ParagraphRevisionID) == "" || strings.TrimSpace(ref.SourceRevisionID) == "" || len(ref.ParagraphID) > 8192 || len(ref.ParagraphRevisionID) > 8192 || len(ref.SourceRevisionID) > 8192 || !utf8.ValidString(ref.ParagraphID) || !utf8.ValidString(ref.ParagraphRevisionID) || !utf8.ValidString(ref.SourceRevisionID) || seen[ref.ParagraphID] {
			return Input{}, errors.New("candidate citations require complete unique paragraph/source revision triples")
		}
		seen[ref.ParagraphID] = true
	}
	input.Citations = append([]Citation{}, input.Citations...)
	var body struct {
		Citations []Citation `json:"citations"`
	}
	if err := json.Unmarshal(input.Payload, &body); err != nil {
		return Input{}, err
	}
	if !equalCitations(input.Citations, body.Citations) {
		return Input{}, errors.New("candidate citations differ from payload citations")
	}
	return input, nil
}

func equalCitations(a, b []Citation) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

// PublishLocked appends one immutable candidate. The caller must hold the
// project mutation lock across task validation, publication, and projection.
// A task has one publication even when an identical retry uses another key.
func PublishLocked(projectDir string, input Input) (Record, bool, error) {
	input, err := prepare(input)
	if err != nil {
		return Record{}, false, err
	}
	records, data, err := loadRecords(projectDir)
	if err != nil {
		return Record{}, false, err
	}
	selections, _, err := loadSelections(projectDir, records)
	if err != nil {
		return Record{}, false, err
	}
	for _, record := range records {
		if record.TaskID != input.TaskID {
			continue
		}
		if record.Submission != input.Submission {
			return Record{}, false, ErrConflict
		}
		previous := recordInput(record)
		// A retry may omit its original automatically chosen parent and may
		// use another retry key, but cannot redefine any immutable task input.
		if input.ParentID == "" {
			input.ParentID = previous.ParentID
		}
		input.SubmissionKey = previous.SubmissionKey
		oldJSON, _ := json.Marshal(previous)
		newJSON, _ := json.Marshal(input)
		if !bytes.Equal(oldJSON, newJSON) {
			return Record{}, false, ErrConflict
		}
		return record, false, nil
	}
	if input.ParentID == "" {
		parent, _, found, err := EffectiveState(records, selections, input.LogicalKey)
		if err != nil {
			return Record{}, false, err
		}
		if found {
			input.ParentID = parent.ID
		}
	}
	record := Record{Version: Version, ID: "candidate-" + ids.NewULID(), LogicalKey: input.LogicalKey, Kind: input.Kind, ChapterID: input.ChapterID, ParentID: input.ParentID, RunID: input.RunID, TaskID: input.TaskID, TaskSignature: input.TaskSignature, SourceSignature: input.SourceSignature, ContextSignature: input.ContextSignature, SelectionSignature: input.SelectionSignature, ContractVersion: input.ContractVersion, InstructionVersion: input.InstructionVersion, PayloadHash: hash(input.Payload), SubmissionKey: input.SubmissionKey, SubmissionHash: hash([]byte(input.Submission)), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Contract: input.Contract, Payload: input.Payload, Submission: input.Submission, Citations: input.Citations, Provenance: input.Provenance}
	if err := validateRecords(append(append([]Record{}, records...), record)); err != nil {
		return Record{}, false, err
	}
	if err := appendJournal(projectDir, Path, data, record); err != nil {
		return Record{}, false, err
	}
	return record, true, nil
}

func Load(projectDir string) ([]Record, error) {
	records, _, err := loadRecords(projectDir)
	return records, err
}

func LoadSelections(projectDir string) ([]Selection, error) {
	records, err := Load(projectDir)
	if err != nil {
		return nil, err
	}
	selections, _, err := loadSelections(projectDir, records)
	return selections, err
}

func Validate(projectDir string) error {
	_, err := LoadSelections(projectDir)
	return err
}

// FindSubmission looks up an exact retry identity without checking freshness.
func FindSubmission(projectDir, taskID, key string) (Record, bool, error) {
	records, err := Load(projectDir)
	if err != nil {
		return Record{}, false, err
	}
	for _, record := range records {
		if record.TaskID == taskID && record.SubmissionKey == key {
			return record, true, nil
		}
	}
	return Record{}, false, nil
}

func Effective(records []Record, selections []Selection, logicalKey string) (Record, bool, error) {
	record, _, found, err := EffectiveState(records, selections, logicalKey)
	return record, found, err
}

// EffectiveState returns the explicit selection revision, or empty before any
// selection. Later candidate publications never silently replace the first.
func EffectiveState(records []Record, selections []Selection, logicalKey string) (Record, string, bool, error) {
	if err := validateRecords(records); err != nil {
		return Record{}, "", false, err
	}
	if err := validateSelections(records, selections); err != nil {
		return Record{}, "", false, err
	}
	byID, effective, revisions := selectionState(records, selections)
	id, found := effective[logicalKey]
	if !found {
		return Record{}, "", false, nil
	}
	return byID[id], revisions[logicalKey], true, nil
}

// SelectLocked binds a deliberate proposal selection to its exact candidate
// payload and the caller's observed effective candidate/selection revision.
func SelectLocked(projectDir, candidateID, expectedCandidateID, expectedRevision, baseHash, note string) (Selection, error) {
	if len(note) > 8192 || !utf8.ValidString(note) {
		return Selection{}, errors.New("selection note exceeds its byte limit")
	}
	records, _, err := loadRecords(projectDir)
	if err != nil {
		return Selection{}, err
	}
	selections, data, err := loadSelections(projectDir, records)
	if err != nil {
		return Selection{}, err
	}
	byID, effective, revisions := selectionState(records, selections)
	target, ok := byID[candidateID]
	if !ok {
		return Selection{}, ErrNotFound
	}
	if target.PayloadHash != baseHash || effective[target.LogicalKey] != expectedCandidateID || revisions[target.LogicalKey] != expectedRevision {
		return Selection{}, ErrConflict
	}
	selection := Selection{Version: SelectionVersion, ID: "selection-" + ids.NewULID(), LogicalKey: target.LogicalKey, CandidateID: target.ID, BaseHash: target.PayloadHash, PreviousCandidateID: effective[target.LogicalKey], ParentRevision: revisions[target.LogicalKey], CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Note: note}
	if err := validateSelections(records, append(append([]Selection{}, selections...), selection)); err != nil {
		return Selection{}, err
	}
	if err := appendJournal(projectDir, SelectionsPath, data, selection); err != nil {
		return Selection{}, err
	}
	return selection, nil
}

func selectionState(records []Record, selections []Selection) (map[string]Record, map[string]string, map[string]string) {
	byID, effective, revisions := map[string]Record{}, map[string]string{}, map[string]string{}
	for _, record := range records {
		byID[record.ID] = record
		if effective[record.LogicalKey] == "" {
			effective[record.LogicalKey] = record.ID
		}
	}
	for _, selection := range selections {
		effective[selection.LogicalKey], revisions[selection.LogicalKey] = selection.CandidateID, selection.ID
	}
	return byID, effective, revisions
}

func validateID(id, prefix string) bool {
	if !strings.HasPrefix(id, prefix) || len(id) != len(prefix)+26 {
		return false
	}
	_, err := ulid.ParseStrict(strings.TrimPrefix(id, prefix))
	return err == nil
}

func validateRecords(records []Record) error {
	byID, byTask, first := map[string]Record{}, map[string]bool{}, map[string]bool{}
	for _, record := range records {
		if record.Version != Version || !validateID(record.ID, "candidate-") {
			return fmt.Errorf("%w: unsupported version or invalid candidate ID", ErrInvalidJournal)
		}
		if _, exists := byID[record.ID]; exists || byTask[record.TaskID] {
			return fmt.Errorf("%w: duplicate candidate or task ID", ErrInvalidJournal)
		}
		if _, err := time.Parse(time.RFC3339Nano, record.CreatedAt); err != nil {
			return fmt.Errorf("%w: invalid candidate timestamp", ErrInvalidJournal)
		}
		input, err := prepare(recordInput(record))
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidJournal, err)
		}
		if !bytes.Equal(input.Payload, record.Payload) || !bytes.Equal(input.Contract, record.Contract) || !bytes.Equal(input.Provenance, record.Provenance) || record.PayloadHash != hash(input.Payload) || record.SubmissionHash != hash([]byte(record.Submission)) {
			return fmt.Errorf("%w: noncanonical content or hash mismatch", ErrInvalidJournal)
		}
		if record.ParentID != "" {
			parent, ok := byID[record.ParentID]
			if !ok || parent.LogicalKey != record.LogicalKey {
				return fmt.Errorf("%w: candidate parent is missing, later, or out of scope", ErrInvalidJournal)
			}
		} else if first[record.LogicalKey] {
			return fmt.Errorf("%w: alternative has no parent candidate", ErrInvalidJournal)
		}
		byID[record.ID], byTask[record.TaskID], first[record.LogicalKey] = record, true, true
	}
	return nil
}

func validateSelections(records []Record, selections []Selection) error {
	byID, effective, revisions := selectionState(records, nil)
	seen := map[string]bool{}
	for _, selection := range selections {
		if selection.Version != SelectionVersion || !validateID(selection.ID, "selection-") || seen[selection.ID] {
			return fmt.Errorf("%w: unsupported or duplicate selection ID/version", ErrInvalidJournal)
		}
		target, found := byID[selection.CandidateID]
		if !found || target.LogicalKey != selection.LogicalKey || target.PayloadHash != selection.BaseHash {
			return fmt.Errorf("%w: selection candidate or hash does not resolve", ErrInvalidJournal)
		}
		if selection.ParentRevision != revisions[selection.LogicalKey] || selection.PreviousCandidateID != effective[selection.LogicalKey] {
			return fmt.Errorf("%w: selection revision chain mismatch", ErrInvalidJournal)
		}
		if len(selection.Note) > 8192 {
			return fmt.Errorf("%w: oversized selection note", ErrInvalidJournal)
		}
		if _, err := time.Parse(time.RFC3339Nano, selection.CreatedAt); err != nil {
			return fmt.Errorf("%w: invalid selection timestamp", ErrInvalidJournal)
		}
		effective[selection.LogicalKey], revisions[selection.LogicalKey], seen[selection.ID] = selection.CandidateID, selection.ID, true
	}
	return nil
}
