package analysis_test

import (
	"reflect"
	"testing"

	"github.com/nusapuksic/story/internal/analysis"
)

func TestSelectGoalsCatalogAndLegacyAliases(t *testing.T) {
	aliases := map[string]string{"scenes": "scene-analysis", "scene-cards": "scene-analysis", "summaries": "chapter-summary", "entities": "character-map", "character-identities": "character-map", "principals": "role-analysis", "verification": "semantic-review"}
	for alias, want := range aliases {
		got, err := analysis.SelectGoals("", alias, false)
		if err != nil || !reflect.DeepEqual(got, []string{want}) {
			t.Errorf("layer %s: goals=%v err=%v", alias, got, err)
		}
	}
	for _, goal := range analysis.Goals() {
		got, err := analysis.SelectGoals(goal, "", false)
		if err != nil || !reflect.DeepEqual(got, []string{goal}) {
			t.Errorf("goal %s: goals=%v err=%v", goal, got, err)
		}
	}
	all, err := analysis.SelectGoals("", "", true)
	if err != nil || !reflect.DeepEqual(all, analysis.Goals()) {
		t.Fatalf("all selection: %v %v", all, err)
	}
	empty, err := analysis.SelectGoals("", "", false)
	if err != nil || len(empty) != 0 {
		t.Fatalf("catalog request creates work: %v %v", empty, err)
	}
	// Callers may sort or modify their catalog without changing the registry.
	all[0] = "unknown"
	if analysis.Goals()[0] != "scene-analysis" {
		t.Fatal("catalog exposes mutable registry")
	}
}

func TestSelectGoalsRejectsAmbiguousAndUnknownSelection(t *testing.T) {
	for _, tc := range []struct {
		goal, layer string
		all         bool
	}{
		{"scene-analysis", "scenes", false},
		{"scene-analysis", "", true},
		{"", "scenes", true},
		{"unknown", "", false},
		{"", "unknown", false},
	} {
		if got, err := analysis.SelectGoals(tc.goal, tc.layer, tc.all); err == nil {
			t.Errorf("ambiguous/unknown selection accepted: %+v => %v", tc, got)
		}
	}
}
