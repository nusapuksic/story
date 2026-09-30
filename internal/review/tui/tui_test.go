package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestDetailSeparatesEffectiveGeneratedAndSource(t *testing.T) {
	d := Detail{
		Item:      Item{ID: "scene_card:sc-1", Kind: "scene_card", Title: "The bell", Status: "draft", RunID: "run-1"},
		Generated: json.RawMessage(`{"title":"The bell","summary":"Old interpretation","claims":[{"statement":"The bell rang","evidence":["p-1"]}]}`),
		Effective: json.RawMessage(`{"title":"The bell","summary":"Author correction","claims":[{"statement":"The bell rang","evidence":["p-1"]}]}`),
		Evidence:  []Evidence{{ID: "p-1", Text: "Zvonec je zazvonil."}},
		Recovery:  "fallback after invalid extraction",
	}
	got := renderDetail(d)
	for _, part := range []string{"Effective value", "Author correction", "Original generated value", "Old interpretation", "Source paragraphs", "Zvonec je zazvonil.", "fallback after invalid extraction"} {
		if !strings.Contains(got, part) {
			t.Fatalf("detail missing %q:\n%s", part, got)
		}
	}
}

func TestEditorPayloadPreservesMetadataAndDropsEmptyClaimSlots(t *testing.T) {
	record := map[string]any{}
	if err := json.Unmarshal([]byte(`{"record_type":"scene_card","scene_id":"sc-1","title":"Title","summary":"Summary","claims":[{"statement":"A","evidence":["p-1"]},{"statement":"","evidence":[]}],"generation":{"run_id":"run-1"}}`), &record); err != nil {
		t.Fatal(err)
	}
	e := &editor{record: record, base: Detail{Item: Item{Kind: "scene_card"}}}
	payload, err := e.payload()
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		SceneID    string `json:"scene_id"`
		Claims     []any  `json:"claims"`
		Generation struct {
			RunID string `json:"run_id"`
		} `json:"generation"`
	}
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	if got.SceneID != "sc-1" || got.Generation.RunID != "run-1" || len(got.Claims) != 1 {
		t.Fatalf("unexpected payload: %s", payload)
	}
}

func TestIdentityListsSurviveSelection(t *testing.T) {
	for _, input := range []any{[]string{"e-1", "e-2"}, []any{"e-1", "e-2"}} {
		got := stringList(input)
		if strings.Join(got, ",") != "e-1,e-2" {
			t.Fatalf("list %T: %v", input, got)
		}
	}
}

func TestHeaderShowsCompileResultsAndUrgentReviewCounts(t *testing.T) {
	s := &screen{
		opts: Options{ProjectName: "Bell", LastCompile: "completed"},
		items: []Item{
			{Kind: "scene_card", Status: "unreviewed", Flags: []string{"fallback", "needs review"}},
			{Kind: "scene_card", Status: "draft", Flags: []string{"needs review"}},
			{Kind: "chapter_summary", Status: "accepted"},
			{Kind: "book_summary", Status: "unreviewed"},
			{Kind: "character_identities", Status: "rejected"},
		},
	}
	got := s.headerText()
	for _, part := range []string{"Bell", "Last compile: completed", "2 cards", "2 summaries", "1 identity", "fallback 1", "needs review 2", "unreviewed 2", "draft 1", "accepted 1", "rejected 1"} {
		if !strings.Contains(got, part) {
			t.Fatalf("header missing %q: %s", part, got)
		}
	}
}

func TestHeaderCountsCharactersInIdentitySnapshot(t *testing.T) {
	s := &screen{items: []Item{{Kind: "character_identities", Status: "unreviewed"}}, identityCount: countIdentityRecords(json.RawMessage(`[{"character_id":"c-1"},{"character_id":"c-2"}]`)), identityCountKnown: true}
	if got := s.headerText(); !strings.Contains(got, "2 identities") {
		t.Fatalf("wrong identity count: %s", got)
	}
}

func TestIdentityEditorInitializesAndSwitchesWithoutRebuildingRecursively(t *testing.T) {
	app := tview.NewApplication()
	pages := tview.NewPages()
	pages.AddPage("main", tview.NewTextView(), true, true)
	app.SetRoot(pages, true)
	s := &screen{app: app, pages: pages, page: "main"}
	e := &editor{
		screen: s,
		base:   Detail{Item: Item{ID: "character_identities", Kind: "character_identities", Title: "Characters"}},
		groups: []map[string]any{
			{"canonical_name": "Ada", "source_entity_ids": []any{"e-1"}},
			{"canonical_name": "Bela", "source_entity_ids": []any{"e-2"}},
		},
	}
	s.editor = e
	e.build() // AddDropDown formerly invoked the callback here, causing unbounded recursion.
	if e.group != 0 {
		t.Fatalf("initial group = %d", e.group)
	}
	if field, _ := e.form.GetFocusedItemIndex(); field != 1 {
		t.Fatalf("focus should start on canonical name, got item %d", field)
	}
	if _, ok := app.GetFocus().(*tview.InputField); !ok {
		t.Fatalf("application focus should be a name input, got %T", app.GetFocus())
	}
	selector := e.form.GetFormItem(0).(*tview.DropDown)
	selector.SetCurrentOption(1)
	if e.group != 1 {
		t.Fatalf("selected group = %d", e.group)
	}
	name := e.form.GetFormItemByLabel("Canonical name").(*tview.InputField)
	if got := name.GetText(); got != "Bela" {
		t.Fatalf("name field = %q", got)
	}
	if field, _ := e.form.GetFocusedItemIndex(); field != 1 {
		t.Fatalf("focus after switch should be name, got item %d", field)
	}
	if app.GetFocus() != name {
		t.Fatalf("application focus stayed on %T instead of selected name", app.GetFocus())
	}
}

func TestIdentityEditorTypingGoesToNameOnSimulatedScreen(t *testing.T) {
	app := tview.NewApplication()
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatal(err)
	}
	app.SetScreen(sim)
	pages := tview.NewPages()
	pages.AddPage("main", tview.NewTextView(), true, true)
	app.SetRoot(pages, true)
	s := &screen{app: app, pages: pages, page: "main"}
	e := &editor{screen: s, base: Detail{Item: Item{ID: "character_identities", Kind: "character_identities", Title: "Characters"}}, groups: []map[string]any{{"canonical_name": "Ada", "source_entity_ids": []any{"e-1"}}}}
	s.editor = e
	e.build()
	name := e.form.GetFormItemByLabel("Canonical name").(*tview.InputField)
	changed := make(chan string, 1)
	name.SetChangedFunc(func(text string) { changed <- text })
	runDone := make(chan error, 1)
	go func() { runDone <- app.Run() }()
	defer func() { app.Stop(); <-runDone }()
	sim.PostEvent(tcell.NewEventKey(tcell.KeyRune, 'Ž', tcell.ModNone))
	select {
	case got := <-changed:
		if !strings.Contains(got, "Ž") {
			t.Fatalf("typed character went to wrong input: %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("typing did not reach canonical name input")
	}
}
