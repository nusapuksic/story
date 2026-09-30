package main

import (
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/nusapuksic/story/internal/compiler"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/query"
	"github.com/nusapuksic/story/internal/review"
	"github.com/nusapuksic/story/internal/store"
)

func characterRoleContextForAsk(p *project.Project) ([]query.CharacterRoleContext, error) {
	records, snapshot, err := compiler.ReadLatestCharacterRoles(p.Path(filepath.Join(project.ModelDir, "character_roles.jsonl")))
	if err != nil {
		return nil, err
	}
	identities, err := review.Open(p).Show("character_identities")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if err == nil && reviewedIdentitiesMakeRolesStale(identities, snapshot) {
		return nil, nil
	}
	out := make([]query.CharacterRoleContext, 0, len(records))
	for _, rec := range records {
		if strings.TrimSpace(rec.CharacterID) == "" || strings.TrimSpace(rec.CanonicalName) == "" {
			continue
		}
		out = append(out, query.CharacterRoleContext{
			RecordType:      rec.RecordType,
			CharacterID:     rec.CharacterID,
			SourceEntityIDs: copyStrings(rec.SourceEntityIDs),
			CanonicalName:   rec.CanonicalName,
			Aliases:         copyStrings(rec.Aliases),
			Classification:  rec.Classification,
			Role:            rec.Role,
			Confidence:      rec.Confidence,
			Evidence:        characterRoleEvidenceForAsk(rec.Evidence),
			Status:          rec.Status,
		})
	}
	return out, nil
}

func reviewedIdentitiesMakeRolesStale(item review.Item, snapshot *compiler.CharacterRolesSnapshotRecord) bool {
	if item.Stale || item.Status == "draft" || item.Status == "rejected" || item.Status == "superseded" {
		return true
	}
	if item.Status != "accepted" || string(item.Base) == string(item.Effective) {
		return false
	}
	if snapshot == nil {
		return true
	}
	committed, err := time.Parse(time.RFC3339Nano, snapshot.CommittedAt)
	if err != nil {
		return true
	}
	for _, event := range item.History {
		if event.Action != "draft" || event.BaseHash != item.BaseHash {
			continue
		}
		changedAt, err := time.Parse(time.RFC3339Nano, event.Timestamp)
		if err != nil || !committed.After(changedAt) {
			return true
		}
	}
	return false
}

func characterRoleEvidenceForAsk(values []compiler.CharacterRoleEvidence) []query.CharacterRoleEvidence {
	if len(values) == 0 {
		return nil
	}
	out := make([]query.CharacterRoleEvidence, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value.SceneID) == "" {
			continue
		}
		out = append(out, query.CharacterRoleEvidence{
			SceneID: value.SceneID,
			Reason:  value.Reason,
		})
	}
	return out
}
