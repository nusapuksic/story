package review

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/legacyanalysis"
)

func (s *Service) validateReplacement(item Item, replacement json.RawMessage) (json.RawMessage, error) {
	if !json.Valid(replacement) {
		return nil, errors.New("replacement is not valid JSON")
	}
	switch item.Type {
	case "scene_card":
		return validateCard(item, replacement)
	case "chapter_summary", "book_summary":
		return s.validateSummary(item, replacement)
	case "character_identities":
		return validateIdentities(item, replacement)
	default:
		return nil, fmt.Errorf("target %s is not editable", item.Target)
	}
}

func decodeExact(raw json.RawMessage, dst any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dst)
}

func validateCard(item Item, raw json.RawMessage) (json.RawMessage, error) {
	var base, edited legacyanalysis.SceneCardRecord
	if err := json.Unmarshal(item.Base, &base); err != nil {
		return nil, err
	}
	// Top-level evidence is a legacy derived field. Claim citations are the
	// source of truth, so editors may omit it entirely.
	var editFields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &editFields); err != nil {
		return nil, err
	}
	delete(editFields, "evidence")
	// A correction invalidates verification of the generated value. It is
	// omitted from the draft whether an editor included it or not.
	delete(editFields, "verification")
	cleaned, err := json.Marshal(editFields)
	if err != nil {
		return nil, err
	}
	if err := decodeExact(cleaned, &edited); err != nil {
		return nil, err
	}
	if edited.RecordType != base.RecordType || edited.SceneID != base.SceneID || edited.Generation != base.Generation || edited.Status != base.Status || !equalJSON(edited.Recovery, base.Recovery) {
		return nil, errors.New("scene card structural ID, generation, status and recovery are read-only")
	}
	if strings.TrimSpace(edited.Title) == "" || strings.TrimSpace(edited.Summary) == "" {
		return nil, errors.New("scene card title and summary are required")
	}
	if len(edited.Claims) < 1 || len(edited.Claims) > 4 {
		return nil, errors.New("scene card requires 1–4 claims")
	}
	allowed := map[string]bool{}
	for _, p := range item.Paragraphs {
		allowed[p.ID] = true
	}
	for _, claim := range edited.Claims {
		if strings.TrimSpace(claim.Statement) == "" || len(claim.Evidence) == 0 {
			return nil, errors.New("each claim requires a statement and citations")
		}
		for _, id := range claim.Evidence {
			if !allowed[id] {
				return nil, fmt.Errorf("claim citation %q is outside this scene", id)
			}
		}
	}
	// The old model verification applies only to the generated value.
	edited.Verification = nil
	return json.Marshal(edited)
}

func (s *Service) validateSummary(item Item, raw json.RawMessage) (json.RawMessage, error) {
	var base, edited legacyanalysis.SummaryRecord
	if err := json.Unmarshal(item.Base, &base); err != nil {
		return nil, err
	}
	if err := decodeExact(raw, &edited); err != nil {
		return nil, err
	}
	if edited.RecordType != base.RecordType || edited.ChapterID != base.ChapterID || edited.ChapterTitle != base.ChapterTitle || edited.Generation != base.Generation || edited.Status != base.Status {
		return nil, errors.New("summary source ID, generation and status are read-only")
	}
	if strings.TrimSpace(edited.Summary) == "" {
		return nil, errors.New("summary text is required")
	}
	if item.Type == "chapter_summary" {
		allowed := map[string]bool{}
		for _, p := range item.Paragraphs {
			allowed[p.ID] = true
		}
		for _, id := range edited.Evidence {
			if !allowed[id] {
				return nil, fmt.Errorf("summary evidence %q is outside chapter", id)
			}
		}
		if !equalJSON(edited.SourceRecords, base.SourceRecords) || !equalJSON(edited.CharacterFinalStates, base.CharacterFinalStates) {
			return nil, errors.New("chapter summary source records and character states are read-only")
		}
	} else {
		items, err := s.List()
		if err != nil {
			return nil, err
		}
		chapters := map[string]bool{}
		for _, one := range items {
			if one.Type == "chapter_summary" {
				chapters[strings.TrimPrefix(one.Target, "chapter_summary:")] = true
			}
		}
		for _, id := range append(append([]string{}, edited.Evidence...), edited.SourceRecords...) {
			if !chapters[id] {
				return nil, fmt.Errorf("book summary references missing chapter summary %q", id)
			}
		}
		identities, err := s.Show("character_identities")
		if err == nil {
			var records []legacyanalysis.CharacterIdentityRecord
			if err := json.Unmarshal(identities.Effective, &records); err != nil {
				return nil, err
			}
			known := map[string]bool{}
			for _, rec := range records {
				known[rec.CharacterID] = true
			}
			for _, state := range edited.CharacterFinalStates {
				if !known[state.CharacterID] {
					return nil, fmt.Errorf("unknown character %q", state.CharacterID)
				}
			}
		} else if len(edited.CharacterFinalStates) > 0 {
			return nil, errors.New("character identities are unavailable")
		}
	}
	return json.Marshal(edited)
}

func validateIdentities(item Item, raw json.RawMessage) (json.RawMessage, error) {
	var base, edited []legacyanalysis.CharacterIdentityRecord
	if err := json.Unmarshal(item.Base, &base); err != nil {
		return nil, err
	}
	var current []legacyanalysis.CharacterIdentityRecord
	if err := json.Unmarshal(item.Effective, &current); err != nil {
		return nil, err
	}
	if err := decodeExact(raw, &edited); err != nil {
		return nil, err
	}
	known := map[string]bool{}
	currentGroups := map[string]legacyanalysis.CharacterIdentityRecord{}
	for _, rec := range base {
		for _, id := range rec.SourceEntityIDs {
			known[id] = true
		}
	}
	for _, rec := range current {
		currentGroups[groupKey(rec.SourceEntityIDs)] = rec
	}
	seen := map[string]bool{}
	usedIDs := map[string]bool{}
	for i := range edited {
		rec := &edited[i]
		if strings.TrimSpace(rec.CanonicalName) == "" || len(rec.SourceEntityIDs) == 0 {
			return nil, errors.New("each identity requires a name and source entities")
		}
		key := groupKey(rec.SourceEntityIDs)
		if prior, ok := currentGroups[key]; ok {
			if rec.CharacterID != prior.CharacterID {
				return nil, fmt.Errorf("character ID for unchanged group %s is read-only", key)
			}
			rec.Generation, rec.Status, rec.RecordType = prior.Generation, prior.Status, prior.RecordType
		} else {
			if rec.CharacterID != "" {
				return nil, errors.New("new identity group ID must be assigned by code")
			}
			rec.CharacterID = ids.NewCharacterID()
			rec.RecordType = "character_identity"
			rec.Status = "generated"
			if len(base) > 0 {
				rec.Generation = base[0].Generation
			}
		}
		if usedIDs[rec.CharacterID] {
			return nil, fmt.Errorf("duplicate character ID %q", rec.CharacterID)
		}
		usedIDs[rec.CharacterID] = true
		for _, id := range rec.SourceEntityIDs {
			if !known[id] {
				return nil, fmt.Errorf("unknown source entity %q", id)
			}
			if seen[id] {
				return nil, fmt.Errorf("source entity %q belongs to multiple identities", id)
			}
			seen[id] = true
		}
		for _, variant := range rec.Variants {
			if variant.SourceEntityID != "" && !seenInGroup(rec.SourceEntityIDs, variant.SourceEntityID) {
				return nil, fmt.Errorf("variant source entity %q outside identity", variant.SourceEntityID)
			}
		}
	}
	if len(seen) != len(known) {
		return nil, errors.New("identity groups must cover every current source entity exactly once")
	}
	sort.Slice(edited, func(i, j int) bool { return edited[i].CharacterID < edited[j].CharacterID })
	return json.Marshal(edited)
}

func seenInGroup(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
func groupKey(ids []string) string {
	copy := append([]string(nil), ids...)
	sort.Strings(copy)
	return strings.Join(copy, "\x00")
}
func equalJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}
