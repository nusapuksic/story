package query_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/provider"
	"github.com/nusapuksic/story/internal/query"
	"github.com/nusapuksic/story/internal/store"
)

type fakeDecider struct {
	responses []decision.Response
	err       error
	requests  []decision.Request
}

func (f *fakeDecider) Decide(_ context.Context, req decision.Request) (decision.Response, error) {
	f.requests = append(f.requests, req)
	if f.err != nil {
		return decision.Response{}, f.err
	}
	if len(f.responses) == 0 {
		return decision.Response{}, nil
	}
	r := f.responses[0]
	f.responses = f.responses[1:]
	return r, nil
}
func (f *fakeDecider) CheckReady(context.Context, string) (string, error)   { return "fake", nil }
func (f *fakeDecider) Models(context.Context) ([]decision.ModelInfo, error) { return nil, nil }

func choiceResponse(id, selected string, probabilities map[string]float64) decision.Response {
	return decision.Response{Model: "fake-decision", DoneReason: "decide", Answers: map[string]decision.Answer{id: {Type: "choice", Choice: selected, Confidence: 0.95, Probabilities: probabilities}}}
}

func TestAskBoundedUsesBookOrientedTriageAndSeparateEvidenceCall(t *testing.T) {
	st := openTestStore(t)
	seedStore(t, st)
	decider := &fakeDecider{responses: []decision.Response{
		choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.96, "open_ended": 0.03, "uncertain": 0.01}),
		choiceResponse(query.BoundedTemplateVersion, "yes", map[string]float64{"yes": 0.96, "no": 0.02, "unknown": 0.02}),
	}}
	loaded := false
	ans, err := query.Ask(context.Background(), st, nil, "", "Does Mara put the letter beneath the stove?", query.Options{Decider: decider, DecisionModel: "fake-decision", LoadDiscussion: func() (provider.Provider, string, error) { loaded = true; return nil, "", errors.New("must not load") }})
	if err != nil {
		t.Fatal(err)
	}
	if loaded || ans.Answer != "Yes." || len(decider.requests) != 2 {
		t.Fatalf("answer=%+v loaded=%v requests=%d", ans, loaded, len(decider.requests))
	}
	triage := decider.requests[0].State.(map[string]any)
	if _, ok := triage["paragraphs"]; ok {
		t.Fatal("triage sent evidence")
	}
	if triage["domain"] != "book" {
		t.Fatalf("triage domain=%v", triage["domain"])
	}
	if _, ok := triage["summary"]; ok {
		t.Fatal("triage included a summary when none was supplied")
	}
	if strings.Contains(strings.Join([]string{triage["question"].(string), triage["mode"].(string)}, " "), "Mara placed") {
		t.Fatal("triage leaked manuscript")
	}
	state := decider.requests[1].State.(map[string]any)
	if len(state["paragraphs"].([]map[string]string)) == 0 {
		t.Fatal("bounded call lacked evidence")
	}
}

func TestAskTriageSummarySelectsOnlyMatchingScopeAndCapsText(t *testing.T) {
	longBook := strings.Repeat("A long book summary about Mara. ", 100)
	tests := []struct {
		name, chapterID, wantType, wantText string
		summaries                           []query.SummaryContext
	}{
		{
			name:     "book scope",
			wantType: "book_summary",
			wantText: "Mara crosses the mountains.",
			summaries: []query.SummaryContext{
				{RecordType: "chapter_summary", ChapterID: "ch-0001", Summary: "Unrelated chapter detail."},
				{RecordType: "book_summary", Summary: "Mara crosses the mountains.", Evidence: []string{"p-sensitive"}, Themes: []string{"A private theme"}},
			},
		},
		{
			name:      "chapter scope",
			chapterID: "ch-0001",
			wantType:  "chapter_summary",
			wantText:  "Mara finds a letter.",
			summaries: []query.SummaryContext{
				{RecordType: "book_summary", Summary: "Unrelated book detail."},
				{RecordType: "chapter_summary", ChapterID: "ch-0002", Summary: "Unrelated chapter detail."},
				{RecordType: "chapter_summary", ChapterID: "ch-0001", Summary: "Mara finds a letter.", Evidence: []string{"p-sensitive"}},
			},
		},
		{
			name:      "long summary",
			wantType:  "book_summary",
			wantText:  "A long book summary",
			summaries: []query.SummaryContext{{RecordType: "book_summary", Summary: longBook}},
		},
		{
			name:      "multibyte summary",
			wantType:  "book_summary",
			wantText:  "Mara",
			summaries: []query.SummaryContext{{RecordType: "book_summary", Summary: "Mara " + strings.Repeat("ž", 800)}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := openTestStore(t)
			seedStore(t, st)
			decider := &fakeDecider{responses: []decision.Response{
				choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.96, "open_ended": 0.02, "uncertain": 0.02}),
				choiceResponse(query.BoundedTemplateVersion, "unknown", map[string]float64{"yes": 0.02, "no": 0.02, "unknown": 0.96}),
			}}
			_, err := query.Ask(context.Background(), st, nil, "", "Does Mara find the letter?", query.Options{ChapterID: tt.chapterID, Summaries: tt.summaries, Decider: decider, DecisionModel: "fake-decision"})
			if err != nil {
				t.Fatal(err)
			}
			state := decider.requests[0].State.(map[string]any)
			summary, ok := state["summary"].(map[string]string)
			if !ok || summary["type"] != tt.wantType || !strings.Contains(summary["text"], tt.wantText) {
				t.Fatalf("triage summary=%v", state["summary"])
			}
			if len(summary["text"]) > 1200 {
				t.Fatalf("summary exceeds cap: %d bytes", len(summary["text"]))
			}
			if !utf8.ValidString(summary["text"]) {
				t.Fatal("summary cap split a UTF-8 character")
			}
			if strings.Contains(fmt.Sprint(state), "Unrelated") || strings.Contains(fmt.Sprint(state), "p-sensitive") || strings.Contains(fmt.Sprint(state), "A private theme") {
				t.Fatalf("triage leaked unrelated fields: %v", state)
			}
		})
	}
}

func TestAskTriageLoadsCompiledSummaryFromStore(t *testing.T) {
	st := openTestStore(t)
	seedStore(t, st)
	if err := st.InsertSummary(store.SummaryRow{RecordType: "book_summary", Summary: "Mara searches for her brother.", Status: "generated", Evidence: []string{"ch-0001"}}); err != nil {
		t.Fatal(err)
	}
	decider := &fakeDecider{responses: []decision.Response{
		choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.96, "open_ended": 0.02, "uncertain": 0.02}),
		choiceResponse(query.BoundedTemplateVersion, "unknown", map[string]float64{"yes": 0.02, "no": 0.02, "unknown": 0.96}),
	}}
	_, err := query.Ask(context.Background(), st, nil, "", "Does Mara find her brother?", query.Options{Decider: decider, DecisionModel: "fake-decision"})
	if err != nil {
		t.Fatal(err)
	}
	state := decider.requests[0].State.(map[string]any)
	summary, ok := state["summary"].(map[string]string)
	if !ok || summary["text"] != "Mara searches for her brother." {
		t.Fatalf("triage omitted stored summary: %v", state)
	}
}

func TestAskTriageFailureFallsBackToDiscussion(t *testing.T) {
	st := openTestStore(t)
	seedStore(t, st)
	decider := &fakeDecider{err: errors.New("unavailable")}
	prov := &fakeProvider{response: `{"answer":"She places it beneath the stove.","uncertainties":[]}`}
	ans, err := query.Ask(context.Background(), st, prov, "fake-model", "Where does Mara put the letter?", query.Options{Decider: decider, DecisionModel: "fake-decision"})
	if err != nil || ans.Answer == "" || len(prov.requests) != 1 {
		t.Fatalf("answer=%+v err=%v calls=%d", ans, err, len(prov.requests))
	}
}

func TestAskLowConfidenceBoundedAnswerIsUncertain(t *testing.T) {
	st := openTestStore(t)
	seedStore(t, st)
	low := choiceResponse(query.BoundedTemplateVersion, "no", map[string]float64{"yes": 0.3, "no": 0.6, "unknown": 0.1})
	low.Answers[query.BoundedTemplateVersion] = decision.Answer{Type: "choice", Choice: "no", Confidence: 0.6, Probabilities: map[string]float64{"yes": 0.3, "no": 0.6, "unknown": 0.1}}
	decider := &fakeDecider{responses: []decision.Response{choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.96, "open_ended": 0.03, "uncertain": 0.01}), low}}
	ans, err := query.Ask(context.Background(), st, nil, "", "Does Mara put the letter beneath the stove?", query.Options{Decider: decider, DecisionModel: "fake-decision"})
	if err != nil || ans.Answer == "No." || len(ans.Uncertainties) == 0 {
		t.Fatalf("answer=%+v err=%v", ans, err)
	}
}

func TestAskTriageNonBoundedAndInvalidResponsesUseDiscussion(t *testing.T) {
	tests := []struct {
		name     string
		response decision.Response
	}{
		{"open", choiceResponse(query.TriageTemplateVersion, "open_ended", map[string]float64{"bounded": 0.02, "open_ended": 0.96, "uncertain": 0.02})},
		{"uncertain", choiceResponse(query.TriageTemplateVersion, "uncertain", map[string]float64{"bounded": 0.05, "open_ended": 0.05, "uncertain": 0.90})},
		{"low_probability", choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.70, "open_ended": 0.20, "uncertain": 0.10})},
		{"invalid", decision.Response{Model: "fake-decision", DoneReason: "decide", Answers: map[string]decision.Answer{}}},
		{"truncated", func() decision.Response {
			r := choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.96, "open_ended": 0.02, "uncertain": 0.02})
			r.StateTruncated = true
			return r
		}()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := openTestStore(t)
			seedStore(t, st)
			decider := &fakeDecider{responses: []decision.Response{tt.response}}
			prov := &fakeProvider{response: `{"answer":"It is under the stove.","uncertainties":[]}`}
			_, err := query.Ask(context.Background(), st, prov, "fake-model", "Does Mara put the letter beneath the stove?", query.Options{Decider: decider, DecisionModel: "fake-decision"})
			if err != nil || len(prov.requests) != 1 || len(decider.requests) != 1 {
				t.Fatalf("err=%v provider=%d decision=%d", err, len(prov.requests), len(decider.requests))
			}
		})
	}
}

func TestAskUnsupportedBoundedTaskFallsBack(t *testing.T) {
	st := openTestStore(t)
	seedStore(t, st)
	decider := &fakeDecider{responses: []decision.Response{choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.96, "open_ended": 0.02, "uncertain": 0.02})}}
	prov := &fakeProvider{response: `{"answer":"Mara.","uncertainties":[]}`}
	_, err := query.Ask(context.Background(), st, prov, "fake-model", "Who is the main character?", query.Options{Decider: decider, DecisionModel: "fake-decision"})
	if err != nil || len(decider.requests) != 1 || len(prov.requests) != 1 {
		t.Fatalf("err=%v decision=%d provider=%d", err, len(decider.requests), len(prov.requests))
	}
}

func TestAskBoundedUnknownIsNotNo(t *testing.T) {
	st := openTestStore(t)
	seedStore(t, st)
	decider := &fakeDecider{responses: []decision.Response{
		choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.96, "open_ended": 0.02, "uncertain": 0.02}),
		choiceResponse(query.BoundedTemplateVersion, "unknown", map[string]float64{"yes": 0.02, "no": 0.02, "unknown": 0.96}),
	}}
	ans, err := query.Ask(context.Background(), st, nil, "", "Is Mara alive?", query.Options{Decider: decider, DecisionModel: "fake-decision"})
	if err != nil || ans.Answer == "No." || len(ans.Uncertainties) == 0 {
		t.Fatalf("answer=%+v err=%v", ans, err)
	}
}

func TestAskBoundedChapterScopeOnlySendsMatchingParagraphs(t *testing.T) {
	st := openTestStore(t)
	seedStore(t, st)
	if err := st.InsertChapterForTest("ch-0002", 2, "Afterward"); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertParagraphWithTextForTest("p-TESTID0002", "ch-0002", 1, "Mara burns the letter."); err != nil {
		t.Fatal(err)
	}
	decider := &fakeDecider{responses: []decision.Response{
		choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.96, "open_ended": 0.02, "uncertain": 0.02}),
		choiceResponse(query.BoundedTemplateVersion, "yes", map[string]float64{"yes": 0.96, "no": 0.02, "unknown": 0.02}),
	}}
	_, err := query.Ask(context.Background(), st, nil, "", "Does Mara put the letter beneath the stove?", query.Options{ChapterID: "ch-0001", Decider: decider, DecisionModel: "fake-decision"})
	if err != nil {
		t.Fatal(err)
	}
	paragraphs := decider.requests[1].State.(map[string]any)["paragraphs"].([]map[string]string)
	for _, p := range paragraphs {
		if p["chapter"] != "ch-0001" {
			t.Fatalf("wrong chapter paragraph: %v", p)
		}
	}
}

func TestAskExplicitTwoLabelClassification(t *testing.T) {
	st := openTestStore(t)
	seedStore(t, st)
	decider := &fakeDecider{responses: []decision.Response{
		choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.96, "open_ended": 0.02, "uncertain": 0.02}),
		choiceResponse(query.BoundedTemplateVersion, "alive", map[string]float64{"alive": 0.96, "dead": 0.02, "unknown": 0.02}),
	}}
	ans, err := query.Ask(context.Background(), st, nil, "", "Is Mara alive or dead?", query.Options{Decider: decider, DecisionModel: "fake-decision"})
	if err != nil || ans.Answer != "Alive." {
		t.Fatalf("answer=%+v err=%v", ans, err)
	}
	labels := decider.requests[1].Questions[query.BoundedTemplateVersion].Criteria.([]string)
	if strings.Join(labels, ",") != "alive,dead,unknown" {
		t.Fatalf("labels=%v", labels)
	}
}

func TestAskMainCharacterUsesCompleteCompiledCandidates(t *testing.T) {
	st := openTestStore(t)
	seedStore(t, st)
	roles := []query.CharacterRoleContext{{CharacterID: "char-mara", CanonicalName: "Mara", Classification: "principal", Role: "protagonist"}, {CharacterID: "char-june", CanonicalName: "June", Classification: "major_supporting"}}
	decider := &fakeDecider{responses: []decision.Response{
		choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.96, "open_ended": 0.02, "uncertain": 0.02}),
		choiceResponse(query.BoundedTemplateVersion, "character_role:char-mara", map[string]float64{"character_role:char-mara": 0.96, "character_role:char-june": 0.02, "unknown": 0.02}),
	}}
	ans, err := query.Ask(context.Background(), st, nil, "", "Who is the main character?", query.Options{Decider: decider, DecisionModel: "fake-decision", CharacterRoles: roles})
	if err != nil || ans.Answer != "Mara." {
		t.Fatalf("answer=%+v err=%v", ans, err)
	}
	if len(decider.requests) != 2 {
		t.Fatalf("decision calls=%d", len(decider.requests))
	}
	state := decider.requests[1].State.(map[string]any)
	if len(state["character_roles"].([]query.CharacterRoleContext)) != 2 {
		t.Fatal("candidate set was pruned")
	}
}

func TestAskTooManyRoleCandidatesFallsBack(t *testing.T) {
	st := openTestStore(t)
	seedStore(t, st)
	roles := make([]query.CharacterRoleContext, 13)
	for i := range roles {
		roles[i] = query.CharacterRoleContext{CharacterID: fmt.Sprintf("char-%d", i), CanonicalName: fmt.Sprintf("Character %d", i), Classification: "principal"}
	}
	decider := &fakeDecider{responses: []decision.Response{choiceResponse(query.TriageTemplateVersion, "bounded", map[string]float64{"bounded": 0.96, "open_ended": 0.02, "uncertain": 0.02})}}
	prov := &fakeProvider{response: `{"answer":"Mara.","uncertainties":[]}`}
	_, err := query.Ask(context.Background(), st, prov, "fake-model", "Who is the main character?", query.Options{Decider: decider, DecisionModel: "fake-decision", CharacterRoles: roles})
	if err != nil || len(decider.requests) != 1 || len(prov.requests) != 1 {
		t.Fatalf("err=%v decision=%d provider=%d", err, len(decider.requests), len(prov.requests))
	}
}
