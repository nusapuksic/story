package reviewlog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCandidateReviewIdentityBindsTargetAndImmutablePayload(t *testing.T) {
	base := strings.Repeat("a", 64)
	event := Event{Version: Version, EventID: "review-1", Target: "candidate:candidate-one", CandidateID: "candidate-one", BaseHash: base, Action: "accept", Timestamp: "2026-11-05T12:00:00Z"}
	if err := Validate(event); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"accept", "reject", "note", "undo"} {
		e := event
		e.Action = action
		if err := Validate(e); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	for _, change := range []string{"different-ID", "legacy-target", "empty-target", "draft", "supersede", "invalid-hash"} {
		t.Run(change, func(t *testing.T) {
			e := event
			switch change {
			case "different-ID":
				e.CandidateID = "candidate-two"
			case "legacy-target":
				e.Target = "chapter_summary:ch-0001"
			case "empty-target":
				e.Target = "candidate:"
				e.CandidateID = ""
			case "draft":
				e.Action = "draft"
				e.Replacement = json.RawMessage(`{"summary":"replacement"}`)
			case "supersede":
				e.Action = "supersede"
				e.NewTarget = "candidate:candidate-two"
			case "invalid-hash":
				e.BaseHash = strings.Repeat("z", 64)
			}
			if err := Validate(e); err == nil {
				t.Fatal("accepted mismatched or mutable candidate review")
			}
		})
	}
	// The optional field is additive: an exact historical target/base binding
	// remains readable without inventing a CandidateID in an older event.
	event.CandidateID = ""
	if err := Validate(event); err != nil {
		t.Fatal(err)
	}
}

func TestCandidateAcceptanceNeverTransfersToAnotherTargetOrBase(t *testing.T) {
	base := strings.Repeat("a", 64)
	event := Event{Version: Version, EventID: "review-1", Target: "candidate:candidate-one", CandidateID: "candidate-one", BaseHash: base, Action: "accept", Timestamp: "2026-11-05T12:00:00Z"}
	directory := t.TempDir()
	path := filepath.Join(directory, "decisions.jsonl")
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	events, err := Load(path)
	if err != nil || len(events) != 1 || events[0].CandidateID != event.CandidateID {
		t.Fatalf("loaded=%+v err=%v", events, err)
	}
	accepted, err := Resolve(events, event.Target, base)
	if err != nil || accepted.Status != "accepted" {
		t.Fatalf("accepted=%+v err=%v", accepted, err)
	}
	other, err := Resolve(events, "candidate:candidate-two", base)
	if err != nil || other.Status != "unreviewed" || other.Revision != "" {
		t.Fatalf("acceptance transferred: %+v %v", other, err)
	}
	changed, err := Resolve(events, event.Target, strings.Repeat("b", 64))
	if err != nil || changed.Status != "stale" || !changed.Stale {
		t.Fatalf("changed payload accepted: %+v %v", changed, err)
	}
}
