package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nusapuksic/story/internal/review"
	"github.com/nusapuksic/story/internal/reviewlog"
)

func TestReviewedCardNeedsEntityRefresh(t *testing.T) {
	base := json.RawMessage(`{"title":"Before","pov":[],"participants":["Mara"],"entities":[],"locations":[]}`)
	proseEdit := json.RawMessage(`{"title":"After","pov":[],"participants":["Mara"],"entities":[],"locations":[]}`)
	signalEdit := json.RawMessage(`{"title":"Before","pov":[],"participants":["Mara","Lena"],"entities":[],"locations":[]}`)
	changed := time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)
	item := review.Item{Base: base, Effective: proseEdit, Status: "accepted", BaseHash: "hash", History: []reviewlog.Event{{Action: "draft", BaseHash: "hash", Timestamp: changed.Format(time.RFC3339Nano)}}}
	if reviewedCardNeedsEntityRefresh(item, time.Time{}) {
		t.Fatal("prose-only edit should not stale entity context")
	}
	item.Effective = signalEdit
	if !reviewedCardNeedsEntityRefresh(item, changed.Add(-time.Second)) {
		t.Fatal("entity snapshot before signal edit should be stale")
	}
	if reviewedCardNeedsEntityRefresh(item, changed.Add(time.Second)) {
		t.Fatal("entity snapshot after signal edit should be fresh")
	}
	item.Status = "rejected"
	if !reviewedCardNeedsEntityRefresh(item, changed.Add(time.Second)) {
		t.Fatal("rejected card must not feed trusted entity context")
	}
}
