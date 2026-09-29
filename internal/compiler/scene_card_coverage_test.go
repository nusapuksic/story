package compiler

import (
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/store"
)

func TestFullSceneCardCoverageRejectsMissingAndEmptySignals(t *testing.T) {
	scenes := []store.SceneRow{{ID: "sc-1"}, {ID: "sc-2"}}
	cards := []store.SceneCardRow{{SceneID: "sc-1", RawJSON: `{"participants":[],"entities":[]}`}}
	if err := assessSceneCardCoverage(scenes, cards); err == nil || !strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("missing card: %v", err)
	}
	cards = append(cards, store.SceneCardRow{SceneID: "sc-2", RawJSON: `{"participants":[],"entities":[],"pov":[]}`})
	if err := assessSceneCardCoverage(scenes, cards); err == nil || !strings.Contains(err.Error(), "no character or entity signals") {
		t.Fatalf("empty signals: %v", err)
	}
	cards[1].RawJSON = `{"participants":[],"entities":["The harbor"],"pov":[]}`
	if err := assessSceneCardCoverage(scenes, cards); err == nil || !strings.Contains(err.Error(), "no participant or POV signals") {
		t.Fatalf("no character signals: %v", err)
	}
	cards[1].RawJSON = `{"participants":["Mara"],"entities":[],"pov":[]}`
	if err := assessSceneCardCoverage(scenes, cards); err != nil {
		t.Fatalf("card with source signal rejected: %v", err)
	}
}
