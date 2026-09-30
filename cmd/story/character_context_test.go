package main

import (
	"testing"

	"github.com/nusapuksic/story/internal/compiler"
	"github.com/nusapuksic/story/internal/review"
	"github.com/nusapuksic/story/internal/reviewlog"
)

func TestReviewedIdentitiesMakeRolesStale(t *testing.T) {
	base := review.Item{
		Status:    "accepted",
		BaseHash:  "base-hash",
		Base:      []byte(`[{"canonical_name":"Mara"}]`),
		Effective: []byte(`[{"canonical_name":"Mara Vale"}]`),
		History:   []reviewlog.Event{{Action: "draft", BaseHash: "base-hash", Timestamp: "2026-09-29T10:00:00Z"}},
	}
	for _, tc := range []struct {
		name      string
		item      review.Item
		committed string
		want      bool
	}{
		{"older roles", base, "2026-09-29T09:00:00Z", true},
		{"refreshed roles", base, "2026-09-29T11:00:00Z", false},
		{"draft", review.Item{Status: "draft"}, "2026-09-29T11:00:00Z", true},
		{"stale", review.Item{Status: "stale", Stale: true}, "2026-09-29T11:00:00Z", true},
		{"accepted generated unchanged", review.Item{Status: "accepted", Base: []byte(`{}`), Effective: []byte(`{}`)}, "2026-09-29T09:00:00Z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := &compiler.CharacterRolesSnapshotRecord{CommittedAt: tc.committed}
			if got := reviewedIdentitiesMakeRolesStale(tc.item, snapshot); got != tc.want {
				t.Fatalf("stale = %v, want %v", got, tc.want)
			}
		})
	}
}
