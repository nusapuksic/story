package compiler

import (
	"testing"

	"github.com/nusapuksic/story/internal/store"
)

func TestFilterNarratorPOVRefsKeepsNamedCharacterSignals(t *testing.T) {
	refs := []store.ReverseIndexRef{
		{TermType: store.ReverseTermPOV, RawValue: "unspecified", SceneID: "sc-1"},
		{TermType: store.ReverseTermPOV, RawValue: "world narrator", SceneID: "sc-1"},
		{TermType: store.ReverseTermPOV, RawValue: "unspecified world narrator", SceneID: "sc-1"},
		{TermType: store.ReverseTermPOV, RawValue: "Third Person", SceneID: "sc-2"},
		{TermType: store.ReverseTermPOV, RawValue: "Mara", SceneID: "sc-2"},
		{TermType: store.ReverseTermParticipant, RawValue: "Mara", SceneID: "sc-2"},
	}
	filtered := filterNarratorPOVRefs(refs)
	if len(filtered) != 2 || filtered[0].RawValue != "Mara" || filtered[1].TermType != store.ReverseTermParticipant {
		t.Fatalf("filtered refs = %#v", filtered)
	}
	if got := entityTypeForRef(refs[2]); got == "character" {
		t.Fatalf("generic third-person POV classified as %s", got)
	}
}

func TestFilterNarratorPOVRefsRetainsCorroboratedSurface(t *testing.T) {
	refs := []store.ReverseIndexRef{
		{TermType: store.ReverseTermPOV, RawValue: "Narrator", SceneID: "sc-1"},
		{TermType: store.ReverseTermParticipant, RawValue: "Narrator", SceneID: "sc-1"},
	}
	if got := filterNarratorPOVRefs(refs); len(got) != 2 {
		t.Fatalf("corroborated narrator is a participant: %#v", got)
	}
}
