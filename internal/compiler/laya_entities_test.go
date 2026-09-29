package compiler

import (
	"context"
	"testing"

	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/store"
)

type scriptedDecider struct {
	responses []decision.Response
	requests  []decision.Request
}

func (s *scriptedDecider) Decide(_ context.Context, request decision.Request) (decision.Response, error) {
	s.requests = append(s.requests, request)
	if len(s.responses) == 0 {
		return decision.Response{Model: request.Model, Answers: map[string]decision.Answer{}}, nil
	}
	response := s.responses[0]
	s.responses = s.responses[1:]
	return response, nil
}
func (s *scriptedDecider) CheckReady(context.Context, string) (string, error)   { return "laya:en", nil }
func (s *scriptedDecider) Models(context.Context) ([]decision.ModelInfo, error) { return nil, nil }

func choice(label string, probability float64) decision.Answer {
	return decision.Answer{Type: "choice", Choice: label, Probabilities: map[string]float64{label: probability}}
}

func TestLayaEntityTypoPreservesSurfaces(t *testing.T) {
	refs := []store.ReverseIndexRef{
		{TermType: store.ReverseTermParticipant, SceneID: "sc-1", RawValue: "Mara", SourceField: "participants"},
		{TermType: store.ReverseTermParticipant, SceneID: "sc-2", RawValue: "Maraa", SourceField: "participants"},
	}
	client := &scriptedDecider{responses: []decision.Response{{Model: "laya:en", Answers: map[string]decision.Answer{"same_0": choice("same", .98), "typo_0": choice("typo", .97)}}}}
	records, err := decideEntitiesForChapter(context.Background(), nil, store.ChapterRow{ID: "ch-1"}, refs, client, "laya:en", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || len(records[0].Occurrences) != 2 || len(records[0].Flags) != 1 {
		t.Fatalf("records = %#v", records)
	}
	seen := map[string]bool{}
	for _, occ := range records[0].Occurrences {
		for _, surface := range occ.SurfaceTexts {
			seen[surface] = true
		}
	}
	if !seen["Mara"] || !seen["Maraa"] {
		t.Fatalf("lost original spelling: %#v", records)
	}
	if records[0].Generation.Model != "laya:en" {
		t.Fatalf("answering model = %q", records[0].Generation.Model)
	}
}

func TestLayaEntityUncertainPairRemainsSeparate(t *testing.T) {
	refs := []store.ReverseIndexRef{{TermType: store.ReverseTermParticipant, SceneID: "sc-1", RawValue: "Mara"}, {TermType: store.ReverseTermParticipant, SceneID: "sc-2", RawValue: "Maraa"}}
	client := &scriptedDecider{responses: []decision.Response{{Model: "laya:en", Answers: map[string]decision.Answer{"same_0": choice("same", .7), "typo_0": choice("uncertain", .6)}}}}
	records, err := decideEntitiesForChapter(context.Background(), nil, store.ChapterRow{ID: "ch-1"}, refs, client, "laya:en", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("uncertain pair was merged: %#v", records)
	}
}

func TestLayaEntityTypeFromCardOnlySignal(t *testing.T) {
	refs := []store.ReverseIndexRef{{TermType: store.ReverseTermEntity, SceneID: "sc-1", RawValue: "Mara", SourceField: "entities"}}
	client := &scriptedDecider{responses: []decision.Response{{Model: "laya:en", Answers: map[string]decision.Answer{"type_0": choice("character", .94)}}}}
	records, err := decideEntitiesForChapter(context.Background(), nil, store.ChapterRow{ID: "ch-1"}, refs, client, "laya:en", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Type != "character" {
		t.Fatalf("entity type = %#v", records)
	}
}

func TestLayaIdentityUncertainPairRemainsSeparate(t *testing.T) {
	input := testCharacterIdentityInput()
	client := &scriptedDecider{responses: []decision.Response{{Model: "laya:en", Answers: map[string]decision.Answer{"identity_0": choice("same", .8), "typo_0": choice("uncertain", .6)}}}}
	records, err := decideCharacterIdentities(context.Background(), nil, input, nil, client, "laya:en", nil, "", CharacterIdentityGeneration{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 3 {
		t.Fatalf("uncertain identities merged: %#v", records)
	}
}

func TestLayaIdentityRejectsConflictingTransitiveMerge(t *testing.T) {
	input := characterIdentityInput{SourceEntities: []characterIdentitySource{
		{EntityID: "entity-a", CanonicalName: "Mara", EvidenceScenes: []string{"sc-a"}},
		{EntityID: "entity-b", CanonicalName: "Maraa", EvidenceScenes: []string{"sc-b"}},
		{EntityID: "entity-c", CanonicalName: "Marah", EvidenceScenes: []string{"sc-c"}},
	}}
	client := &scriptedDecider{responses: []decision.Response{
		{Model: "laya:en", Answers: map[string]decision.Answer{"identity_0": choice("same", .98), "typo_0": choice("variant", .9), "identity_1": choice("different", .98), "typo_1": choice("variant", .9)}},
		{Model: "laya:en", Answers: map[string]decision.Answer{"identity_0": choice("same", .98), "typo_0": choice("variant", .9)}},
	}}
	records, err := decideCharacterIdentities(context.Background(), nil, input, nil, client, "laya:en", nil, "", CharacterIdentityGeneration{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("conflicting pair merged transitively: %#v", records)
	}
}

func TestLayaIdentityDoesNotInferUncertainTransitiveMerge(t *testing.T) {
	input := characterIdentityInput{SourceEntities: []characterIdentitySource{
		{EntityID: "entity-a", CanonicalName: "Mara"},
		{EntityID: "entity-b", CanonicalName: "Maraa"},
		{EntityID: "entity-c", CanonicalName: "Marah"},
	}}
	client := &scriptedDecider{responses: []decision.Response{
		{Model: "laya:en", Answers: map[string]decision.Answer{"identity_0": choice("same", .98), "typo_0": choice("variant", .9), "identity_1": choice("uncertain", .7), "typo_1": choice("uncertain", .7)}},
		{Model: "laya:en", Answers: map[string]decision.Answer{"identity_0": choice("same", .98), "typo_0": choice("variant", .9)}},
	}}
	records, err := decideCharacterIdentities(context.Background(), nil, input, nil, client, "laya:en", nil, "", CharacterIdentityGeneration{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("uncertain pair merged transitively: %#v", records)
	}
}

func TestLayaEntityRejectsMixedAnsweringModels(t *testing.T) {
	refs := []store.ReverseIndexRef{
		{TermType: store.ReverseTermEntity, SceneID: "sc-1", RawValue: "Mara"},
		{TermType: store.ReverseTermEntity, SceneID: "sc-1", RawValue: "Castle"},
		{TermType: store.ReverseTermEntity, SceneID: "sc-1", RawValue: "Lantern"},
	}
	client := &scriptedDecider{responses: []decision.Response{
		{Model: "laya:en", Answers: map[string]decision.Answer{"type_0": choice("location", .99), "type_1": choice("object", .99)}},
		{Model: "laya:multilingual", Answers: map[string]decision.Answer{"type_0": choice("character", .99)}},
	}}
	_, err := decideEntitiesForChapter(context.Background(), nil, store.ChapterRow{ID: "ch-1"}, refs, client, "laya:en", nil, "", nil)
	if err == nil {
		t.Fatal("mixed answering models must not be attributed to one model")
	}
}

func TestLayaPrincipalRoleUsesLinkedEvidence(t *testing.T) {
	input := characterRoleInputSet{
		SourceEntities:   []principalSourceEntity{{CharacterID: "char-1", EntityID: "char-1", SourceEntityIDs: []string{"entity-1"}, CanonicalName: "Mara", EvidenceScenes: []string{"sc-1"}}},
		SceneContext:     []principalSceneContext{{SceneID: "sc-1", Summary: "Mara decides to search for her brother.", POV: []string{"Mara"}}},
		SourceScenesByID: map[string]map[string]bool{"char-1": {"sc-1": true}},
	}
	client := &scriptedDecider{responses: []decision.Response{{Model: "laya:en", Answers: map[string]decision.Answer{"prominence": choice("principal", .96), "function": choice("protagonist", .92)}}}}
	records, err := decideCharacterRoles(context.Background(), nil, input, client, "laya:en", nil, "", CharacterRoleGeneration{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Classification != "principal" || records[0].Role != "protagonist" || len(records[0].Evidence) != 1 || records[0].Evidence[0].SceneID != "sc-1" {
		t.Fatalf("roles = %#v", records)
	}
}

func TestLayaPrincipalLowConfidenceAbstains(t *testing.T) {
	input := characterRoleInputSet{SourceEntities: []principalSourceEntity{{CharacterID: "char-1", EntityID: "char-1", SourceEntityIDs: []string{"entity-1"}, CanonicalName: "Mara"}}, SourceScenesByID: map[string]map[string]bool{"char-1": {}}}
	client := &scriptedDecider{responses: []decision.Response{{Model: "laya:en", Answers: map[string]decision.Answer{"prominence": choice("principal", .8), "function": choice("protagonist", .7)}}}}
	records, err := decideCharacterRoles(context.Background(), nil, input, client, "laya:en", nil, "", CharacterRoleGeneration{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Classification != CharacterClassificationUncertain {
		t.Fatalf("low confidence role was promoted: %#v", records)
	}
}
