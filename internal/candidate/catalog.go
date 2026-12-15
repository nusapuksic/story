package candidate

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/reviewlog"
)

const MaxCompareBytes = 1024 * 1024

// View keeps selection, review, and freshness independent. Catalog cannot
// establish current manuscript freshness; the application service supplies it.
// Legacy wrappers remain inspectable without becoming effective v0.2 output.
type View struct {
	Candidate         Record          `json:"candidate"`
	Origin            string          `json:"origin"`
	Effective         bool            `json:"effective"`
	SelectionRevision string          `json:"selection_revision,omitempty"`
	ReviewTarget      string          `json:"review_target,omitempty"`
	ReviewStatus      string          `json:"review_status"`
	ReviewRevision    string          `json:"review_revision,omitempty"`
	ReviewStale       bool            `json:"review_stale"`
	ReviewReplacement json.RawMessage `json:"review_replacement,omitempty"`
	Freshness         string          `json:"freshness"`
	Legacy            bool            `json:"legacy"`
	LegacyEvidence    []string        `json:"legacy_evidence,omitempty"`
}

// Catalog reads canonical alternatives and stable, read-only legacy wrappers.
// It never rewrites an artifact, assigns persistent IDs, or transfers a review
// decision from one candidate or payload to another.
func Catalog(projectDir string) ([]View, error) {
	records, err := Load(projectDir)
	if err != nil {
		return nil, err
	}
	selections, err := LoadSelections(projectDir)
	if err != nil {
		return nil, err
	}
	events, err := reviewlog.Load(filepath.Join(projectDir, "reviews", "decisions.jsonl"))
	if err != nil {
		return nil, err
	}
	// Both loaders validate their journals. Check their shared snapshot once
	// more in case a selection was appended between the independent reads.
	if err := validateSelections(records, selections); err != nil {
		return nil, err
	}
	_, effective, revisions := selectionState(records, selections)
	views := make([]View, 0, len(records))
	for _, record := range records {
		view := View{Candidate: record, Origin: Path, Effective: record.ID == effective[record.LogicalKey], SelectionRevision: revisions[record.LogicalKey], ReviewTarget: "candidate:" + record.ID, Freshness: "not_evaluated"}
		if err := catalogReview(&view, events); err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	legacy, err := catalogLegacy(projectDir, events)
	if err != nil {
		return nil, err
	}
	views = append(views, legacy...)
	sort.Slice(views, func(i, j int) bool {
		left, right := views[i].Candidate, views[j].Candidate
		if left.LogicalKey != right.LogicalKey {
			return left.LogicalKey < right.LogicalKey
		}
		return left.ID < right.ID
	})
	return views, nil
}

func catalogReview(view *View, events []reviewlog.Event) error {
	view.ReviewStatus = "unreviewed"
	if view.ReviewTarget == "" {
		return nil
	}
	hash, err := reviewlog.Hash(view.Candidate.Payload)
	if err != nil {
		return err
	}
	state, err := reviewlog.Resolve(events, view.ReviewTarget, hash)
	if err != nil {
		return err
	}
	view.ReviewStatus, view.ReviewRevision, view.ReviewStale = state.Status, state.Revision, state.Stale
	view.ReviewReplacement = append(json.RawMessage(nil), state.Replacement...)
	return nil
}

type Difference struct {
	Field string          `json:"field"`
	Left  json.RawMessage `json:"left"`
	Right json.RawMessage `json:"right"`
}

type Comparison struct {
	LeftID      string       `json:"left_id"`
	RightID     string       `json:"right_id"`
	Equal       bool         `json:"equal"`
	Differences []Difference `json:"differences"`
}

// Compare reports factual differences in a fixed order. It makes no quality
// judgment. The byte cap bounds the entire serialized comparison response.
func Compare(projectDir, leftID, rightID string) (Comparison, error) {
	views, err := Catalog(projectDir)
	if err != nil {
		return Comparison{}, err
	}
	var left, right *View
	for i := range views {
		if views[i].Candidate.ID == leftID {
			left = &views[i]
		}
		if views[i].Candidate.ID == rightID {
			right = &views[i]
		}
	}
	if left == nil {
		return Comparison{}, fmt.Errorf("candidate %q: %w", leftID, ErrNotFound)
	}
	if right == nil {
		return Comparison{}, fmt.Errorf("candidate %q: %w", rightID, ErrNotFound)
	}
	return CompareViews(*left, *right)
}

// CompareViews lets application services assess freshness before comparison.
func CompareViews(left, right View) (Comparison, error) {
	result := Comparison{LeftID: left.Candidate.ID, RightID: right.Candidate.ID, Equal: true, Differences: []Difference{}}
	fields := []struct {
		name        string
		left, right any
	}{
		{"logical_key", left.Candidate.LogicalKey, right.Candidate.LogicalKey},
		{"kind", left.Candidate.Kind, right.Candidate.Kind},
		{"chapter_id", left.Candidate.ChapterID, right.Candidate.ChapterID},
		{"payload", left.Candidate.Payload, right.Candidate.Payload},
		{"payload_hash", left.Candidate.PayloadHash, right.Candidate.PayloadHash},
		{"citations", left.Candidate.Citations, right.Candidate.Citations},
		{"legacy_evidence", left.LegacyEvidence, right.LegacyEvidence},
		{"source_signature", left.Candidate.SourceSignature, right.Candidate.SourceSignature},
		{"context_signature", left.Candidate.ContextSignature, right.Candidate.ContextSignature},
		{"selection_signature", left.Candidate.SelectionSignature, right.Candidate.SelectionSignature},
		{"contract_version", left.Candidate.ContractVersion, right.Candidate.ContractVersion},
		{"instruction_version", left.Candidate.InstructionVersion, right.Candidate.InstructionVersion},
		{"contract", left.Candidate.Contract, right.Candidate.Contract},
		{"provenance", left.Candidate.Provenance, right.Candidate.Provenance},
		{"run_id", left.Candidate.RunID, right.Candidate.RunID},
		{"task_id", left.Candidate.TaskID, right.Candidate.TaskID},
		{"task_signature", left.Candidate.TaskSignature, right.Candidate.TaskSignature},
		{"parent_id", left.Candidate.ParentID, right.Candidate.ParentID},
		{"created_at", left.Candidate.CreatedAt, right.Candidate.CreatedAt},
		{"effective", left.Effective, right.Effective},
		{"selection_revision", left.SelectionRevision, right.SelectionRevision},
		{"review_target", left.ReviewTarget, right.ReviewTarget},
		{"review_status", left.ReviewStatus, right.ReviewStatus},
		{"review_revision", left.ReviewRevision, right.ReviewRevision},
		{"review_stale", left.ReviewStale, right.ReviewStale},
		{"review_replacement", left.ReviewReplacement, right.ReviewReplacement},
		{"freshness", left.Freshness, right.Freshness},
		{"origin", left.Origin, right.Origin},
		{"legacy", left.Legacy, right.Legacy},
	}
	for _, field := range fields {
		leftJSON, err := json.Marshal(field.left)
		if err != nil {
			return Comparison{}, err
		}
		rightJSON, err := json.Marshal(field.right)
		if err != nil {
			return Comparison{}, err
		}
		leftJSON, err = canonicalCatalogJSON(leftJSON)
		if err != nil {
			return Comparison{}, err
		}
		rightJSON, err = canonicalCatalogJSON(rightJSON)
		if err != nil {
			return Comparison{}, err
		}
		if !bytes.Equal(leftJSON, rightJSON) {
			result.Equal = false
			result.Differences = append(result.Differences, Difference{Field: field.name, Left: leftJSON, Right: rightJSON})
		}
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return Comparison{}, err
	}
	if len(encoded) > MaxCompareBytes {
		return Comparison{}, fmt.Errorf("analysis comparison exceeds %d bytes; inspect the individual candidates", MaxCompareBytes)
	}
	return result, nil
}

func catalogLegacy(projectDir string, events []reviewlog.Event) ([]View, error) {
	modelPath, err := pathpolicy.Resolve(projectDir, "model")
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(modelPath)
	if errors.Is(err, os.ErrNotExist) {
		return []View{}, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("legacy model path must be a directory without a symbolic link")
	}
	files, err := os.ReadDir(modelPath)
	if err != nil {
		return nil, err
	}
	views := []View{}
	seen := map[string]bool{}
	appendWrapper := func(relative, kind string, payload json.RawMessage, reviewTarget string) error {
		view, err := legacyCatalogView(relative, kind, payload, reviewTarget)
		if err != nil {
			return err
		}
		if seen[view.Candidate.ID] {
			return nil
		}
		seen[view.Candidate.ID] = true
		if err := catalogReview(&view, events); err != nil {
			return err
		}
		views = append(views, view)
		return nil
	}
	for _, file := range files {
		relative := "model/" + file.Name()
		if relative == Path || file.IsDir() || !strings.HasSuffix(file.Name(), ".jsonl") {
			continue
		}
		if !file.Type().IsRegular() {
			return nil, fmt.Errorf("legacy artifact %s is not a regular file", relative)
		}
		f, err := os.Open(filepath.Join(modelPath, file.Name()))
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
		identityPending := []json.RawMessage{}
		for line := 1; scanner.Scan(); line++ {
			raw := bytes.TrimSpace(scanner.Bytes())
			if len(raw) == 0 {
				continue
			}
			canonical, err := canonicalCatalogJSON(raw)
			if err != nil {
				f.Close()
				return nil, fmt.Errorf("legacy artifact %s:%d: %w", relative, line, err)
			}
			var header map[string]json.RawMessage
			_ = json.Unmarshal(canonical, &header)
			kind := catalogString(header, "record_type")
			if kind == "" {
				kind = strings.TrimSuffix(file.Name(), ".jsonl")
			}
			if err := appendWrapper(relative, kind, canonical, legacyReviewTarget(kind, header)); err != nil {
				f.Close()
				return nil, err
			}
			if file.Name() == "character_identities.jsonl" {
				switch kind {
				case "character_identity":
					// The historical identity reader decoded its record schema
					// before hashing the aggregate review target. Match those
					// missing-field defaults without importing execution code.
					var identity legacyIdentityRecord
					if err := json.Unmarshal(canonical, &identity); err != nil {
						f.Close()
						return nil, err
					}
					normalized, err := json.Marshal(identity)
					if err != nil {
						f.Close()
						return nil, err
					}
					identityPending = append(identityPending, normalized)
				case "character_identities_snapshot":
					var count int
					if err := json.Unmarshal(header["identity_count"], &count); err != nil || count != len(identityPending) {
						f.Close()
						return nil, fmt.Errorf("legacy artifact %s:%d: identity snapshot count mismatch", relative, line)
					}
					var aggregate []byte
					if len(identityPending) == 0 {
						aggregate = []byte("null")
					} else {
						aggregate, _ = json.Marshal(identityPending)
					}
					if err := appendWrapper(relative, "character_identities", aggregate, "character_identities"); err != nil {
						f.Close()
						return nil, err
					}
					identityPending = nil
				}
			}
		}
		err = scanner.Err()
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("legacy artifact %s: %w", relative, err)
		}
	}
	return views, nil
}

// This is a read-only compatibility shape for the historical aggregate review
// base. Individual wrapper payloads still preserve the complete original JSON.
type legacyIdentityRecord struct {
	RecordType      string   `json:"record_type"`
	CharacterID     string   `json:"character_id"`
	SourceEntityIDs []string `json:"source_entity_ids"`
	CanonicalName   string   `json:"canonical_name"`
	Aliases         []string `json:"aliases,omitempty"`
	Variants        []struct {
		Type           string   `json:"type"`
		Value          string   `json:"value"`
		SourceEntityID string   `json:"source_entity_id,omitempty"`
		Evidence       []string `json:"evidence,omitempty"`
		Reason         string   `json:"reason,omitempty"`
	} `json:"variants,omitempty"`
	Generation struct {
		RunID         string `json:"run_id"`
		Model         string `json:"model"`
		PromptVersion string `json:"prompt_version"`
		GeneratedAt   string `json:"generated_at"`
	} `json:"generation"`
	Status string `json:"status"`
}

func legacyCatalogView(relative, kind string, payload json.RawMessage, reviewTarget string) (View, error) {
	canonical, err := canonicalCatalogJSON(payload)
	if err != nil {
		return View{}, err
	}
	hash, err := reviewlog.Hash(canonical)
	if err != nil {
		return View{}, err
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(canonical, &fields)
	key := "legacy:" + kind
	if reviewTarget != "" {
		key = "legacy:" + reviewTarget
	} else {
		identified := false
		for _, name := range []string{"chapter_id", "scene_id", "entity_id", "character_id", "id", "record_id"} {
			if value := catalogString(fields, name); value != "" {
				key += ":" + name + "=" + url.QueryEscape(value)
				identified = true
			}
		}
		if !identified {
			key += ":payload=" + hash
		}
	}
	idHash := sha256.Sum256([]byte(relative + "\x00" + key + "\x00" + hash))
	provenance := fields["generation"]
	if len(provenance) != 0 {
		provenance, err = canonicalCatalogJSON(provenance)
		if err != nil {
			return View{}, err
		}
	}
	record := Record{Version: "legacy-jsonl-v1", ID: "legacy-" + hex.EncodeToString(idHash[:]), LogicalKey: key, Kind: kind, ChapterID: catalogString(fields, "chapter_id"), Payload: canonical, PayloadHash: "sha256:" + hash, Provenance: provenance, Citations: []Citation{}}
	var decoded any
	_ = json.Unmarshal(canonical, &decoded)
	evidenceSet := map[string]bool{}
	collectLegacyEvidence(decoded, false, evidenceSet)
	evidence := make([]string, 0, len(evidenceSet))
	for ref := range evidenceSet {
		evidence = append(evidence, ref)
	}
	sort.Strings(evidence)
	return View{Candidate: record, Origin: relative, ReviewTarget: reviewTarget, Freshness: "unknown_revision_binding", Legacy: true, LegacyEvidence: evidence}, nil
}

func legacyReviewTarget(kind string, fields map[string]json.RawMessage) string {
	switch kind {
	case "scene_card":
		if id := catalogString(fields, "scene_id"); id != "" {
			return "scene_card:" + id
		}
	case "chapter_summary":
		if id := catalogString(fields, "chapter_id"); id != "" {
			return "chapter_summary:" + id
		}
	case "book_summary":
		return "book_summary"
	}
	return ""
}

func catalogString(fields map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(fields[key], &value)
	return value
}

func canonicalCatalogJSON(raw []byte) (json.RawMessage, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(value)
	return canonical, err
}

func collectLegacyEvidence(value any, inEvidence bool, out map[string]bool) {
	switch value := value.(type) {
	case string:
		if inEvidence && value != "" {
			out[value] = true
		}
	case []any:
		for _, item := range value {
			collectLegacyEvidence(item, inEvidence, out)
		}
	case map[string]any:
		for key, item := range value {
			if key == "evidence" || key == "citations" {
				collectLegacyEvidence(item, true, out)
			} else if inEvidence && (key == "paragraph_id" || key == "scene_id" || key == "entity_id" || key == "character_id") {
				collectLegacyEvidence(item, true, out)
			} else {
				collectLegacyEvidence(item, false, out)
			}
		}
	}
}
