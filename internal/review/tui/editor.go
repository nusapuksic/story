package tui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type editor struct {
	screen *screen
	base   Detail
	record map[string]any
	groups []map[string]any
	group  int
	form   *tview.Form
	frame  *tview.Flex
	before string
}

func (s *screen) openEditor() {
	d := s.current
	if d.ID == "" {
		return
	}
	e := &editor{screen: s, base: d, before: string(d.Effective)}
	if isIdentity(d.Kind) {
		if err := json.Unmarshal(d.Effective, &e.groups); err != nil {
			s.error(err)
			return
		}
	} else {
		if err := json.Unmarshal(d.Effective, &e.record); err != nil {
			s.error(err)
			return
		}
	}
	s.editor = e
	e.build()
}

func isIdentity(kind string) bool { return kind == "character_identities" || kind == "identity" }

func (e *editor) build() {
	s := e.screen
	f := tview.NewForm().SetItemPadding(1)
	f.SetBorder(true).SetTitle("Edit " + e.base.Title + "  —  Ctrl-S save draft, Esc back")
	e.form = f
	switch {
	case isIdentity(e.base.Kind):
		e.identityFields()
	case e.base.Kind == "scene_card":
		e.cardFields()
	case e.base.Kind == "chapter_summary" || e.base.Kind == "book_summary":
		e.summaryFields()
	default:
		s.error(fmt.Errorf("unsupported editable record type %q", e.base.Kind))
		return
	}
	f.AddButton("Save draft", e.save)
	f.AddButton("Cancel", e.cancel)
	if isIdentity(e.base.Kind) {
		// The selector is item 0. Start on the name field so typing edits the
		// identity instead of entering the dropdown's prefix search.
		f.SetFocus(1)
	}
	source := tview.NewTextView().SetDynamicColors(true).SetScrollable(true).SetWrap(true)
	source.SetBorder(true).SetTitle("Source and generated value")
	source.SetText(renderDetail(Detail{Item: e.base.Item, Generated: e.base.Generated, Effective: e.base.Generated, Evidence: e.base.Evidence, AllowedEvidence: e.base.AllowedEvidence, Recovery: e.base.Recovery, Verification: e.base.Verification}))
	e.frame = tview.NewFlex().AddItem(f, 0, 3, true).AddItem(source, 0, 2, false)
	if s.page == "editor" {
		s.pages.RemovePage("editor")
	}
	s.showPage("editor", e.frame, f)
}

func (e *editor) text(key, label string, multiline bool) {
	value := stringValue(e.record, key)
	if multiline {
		e.form.AddTextArea(label, value, 58, 4, 0, func(v string) { e.record[key] = v })
	} else {
		e.form.AddInputField(label, value, 58, nil, func(v string) { e.record[key] = v })
	}
}

func stringList(v any) []string {
	if x, ok := v.([]string); ok {
		return x
	}
	x, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(x))
	for _, y := range x {
		if z, ok := y.(string); ok {
			out = append(out, z)
		}
	}
	return out
}

func (e *editor) list(key, label string) {
	e.form.AddTextArea(label+" (one per line)", strings.Join(stringList(e.record[key]), "\n"), 58, 3, 0, func(v string) { e.record[key] = lines(v) })
}

func lines(s string) []string {
	out := []string{}
	for _, v := range strings.Split(s, "\n") {
		v = strings.TrimSpace(v)
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (e *editor) cardFields() {
	e.text("title", "Title", false)
	e.text("summary", "Summary", true)
	for _, f := range [][2]string{{"pov", "POV"}, {"participants", "Participants"}, {"entities", "Entities"}, {"locations", "Locations"}, {"themes", "Themes"}, {"unresolved", "Unresolved threads"}} {
		e.list(f[0], f[1])
	}
	claims, _ := e.record["claims"].([]any)
	for len(claims) < 4 {
		claims = append(claims, map[string]any{"statement": "", "evidence": []any{}})
	}
	e.record["claims"] = claims
	for i := 0; i < 4; i++ {
		idx := i
		claim, ok := claims[i].(map[string]any)
		if !ok {
			claim = map[string]any{}
			claims[i] = claim
		}
		e.form.AddTextArea(fmt.Sprintf("Claim %d", i+1), stringValue(claim, "statement"), 58, 2, 0, func(v string) { claim["statement"] = v })
		e.form.AddButton(fmt.Sprintf("Claim %d citations: %s", i+1, strings.Join(stringList(claim["evidence"]), ", ")), func() {
			e.chooseEvidence(fmt.Sprintf("Claim %d citations", idx+1), stringList(claim["evidence"]), func(ids []string) { claim["evidence"] = ids; e.build() })
		})
	}
}

func (e *editor) summaryFields() {
	e.text("summary", "Summary", true)
	e.list("themes", "Themes")
	e.list("unresolved", "Unresolved threads")
	if e.base.Kind == "chapter_summary" {
		e.form.AddButton("Evidence paragraphs: "+strings.Join(stringList(e.record["evidence"]), ", "), func() {
			e.chooseEvidence("Summary evidence", stringList(e.record["evidence"]), func(ids []string) { e.record["evidence"] = ids; e.build() })
		})
	}
	if e.base.Kind == "book_summary" {
		states, _ := e.record["character_final_states"].([]any)
		for i, v := range states {
			state, ok := v.(map[string]any)
			if !ok {
				continue
			}
			idx := i
			e.form.AddTextArea("Final state: "+stringValue(state, "character_id"), stringValue(state, "state"), 58, 2, 0, func(v string) { state["state"] = v })
			e.form.AddButton("Remove final state: "+stringValue(state, "character_id"), func() {
				e.record["character_final_states"] = append(states[:idx], states[idx+1:]...)
				e.build()
			})
		}
		e.form.AddButton("Add final character state", e.addFinalState)
	}
}

func (e *editor) addFinalState() {
	identity, err := e.screen.backend.Show(e.screen.ctx, "character_identities")
	if err != nil {
		e.screen.error(err)
		return
	}
	var groups []map[string]any
	if err := json.Unmarshal(identity.Effective, &groups); err != nil {
		e.screen.error(err)
		return
	}
	states, _ := e.record["character_final_states"].([]any)
	used := map[string]bool{}
	for _, row := range states {
		if m, ok := row.(map[string]any); ok {
			used[stringValue(m, "character_id")] = true
		}
	}
	choices := []string{}
	labels := []string{}
	for _, group := range groups {
		id := stringValue(group, "character_id")
		if id != "" && !used[id] {
			choices = append(choices, id)
			labels = append(labels, stringValue(group, "canonical_name")+" ("+id+")")
		}
	}
	if len(choices) == 0 {
		e.screen.error(fmt.Errorf("no additional character identities are available"))
		return
	}
	f := tview.NewForm()
	f.SetBorder(true).SetTitle("Add final character state")
	selected := 0
	f.AddDropDown("Character", labels, 0, func(_ string, idx int) { selected = idx })
	f.AddTextArea("State", "", 52, 3, 0, nil)
	f.AddButton("Add", func() {
		state := f.GetFormItemByLabel("State").(*tview.TextArea).GetText()
		e.record["character_final_states"] = append(states, map[string]any{"character_id": choices[selected], "state": state})
		e.screen.pages.RemovePage("state-picker")
		e.screen.page = "editor"
		e.build()
	})
	f.AddButton("Cancel", func() {
		e.screen.pages.RemovePage("state-picker")
		e.screen.page = "editor"
		e.screen.app.SetFocus(e.form)
	})
	e.screen.showPage("state-picker", centered(f, 72, 12), f)
}

func (e *editor) identityFields() {
	if len(e.groups) == 0 {
		e.groups = append(e.groups, map[string]any{"record_type": "character_identity", "source_entity_ids": []any{}})
	}
	if e.group >= len(e.groups) {
		e.group = len(e.groups) - 1
	}
	g := e.groups[e.group]
	selector := tview.NewDropDown().SetLabel("Identity").SetOptions(identityNames(e.groups), nil).SetCurrentOption(e.group)
	// SetCurrentOption invokes the selected callback. Attach it only after the
	// initial option has been set; otherwise building the form recurses forever.
	selector.SetSelectedFunc(func(_ string, idx int) {
		if idx < 0 || idx == e.group {
			return
		}
		e.group = idx
		e.build()
	})
	e.form.AddFormItem(selector)
	e.form.AddInputField("Canonical name", stringValue(g, "canonical_name"), 58, nil, func(v string) { g["canonical_name"] = v })
	e.form.AddTextArea("Aliases (one per line)", strings.Join(stringList(g["aliases"]), "\n"), 58, 3, 0, func(v string) { g["aliases"] = lines(v) })
	all := e.sourceEntityIDs()
	e.form.AddButton("Source entities: "+strings.Join(stringList(g["source_entity_ids"]), ", "), func() {
		e.chooseValues("Group source entities", all, stringList(g["source_entity_ids"]), func(ids []string) {
			if !sameMembers(ids, stringList(g["source_entity_ids"])) {
				g["character_id"] = ""
			}
			g["source_entity_ids"] = ids
			e.build()
		})
	})
	variants, _ := g["variants"].([]any)
	for i, v := range variants {
		variant, ok := v.(map[string]any)
		if !ok {
			continue
		}
		label := fmt.Sprintf("Variant %d", i+1)
		e.form.AddInputField(label+" type", stringValue(variant, "type"), 36, nil, func(v string) { variant["type"] = v })
		e.form.AddInputField(label+" value", stringValue(variant, "value"), 58, nil, func(v string) { variant["value"] = v })
		e.form.AddInputField(label+" reason", stringValue(variant, "reason"), 58, nil, func(v string) { variant["reason"] = v })
	}
	e.form.AddButton("Add variant", func() {
		g["variants"] = append(variants, map[string]any{"type": "alias", "value": ""})
		e.build()
	})
	e.form.AddButton("Add identity group", func() {
		e.groups = append(e.groups, map[string]any{"record_type": "character_identity", "canonical_name": "", "source_entity_ids": []string{}, "aliases": []string{}})
		e.group = len(e.groups) - 1
		e.build()
	})
	e.form.AddButton("Remove this group", func() {
		if len(e.groups) <= 1 {
			e.screen.error(fmt.Errorf("at least one identity group is required"))
			return
		}
		e.groups = append(e.groups[:e.group], e.groups[e.group+1:]...)
		e.group = 0
		e.build()
	})
}

func identityNames(groups []map[string]any) []string {
	names := make([]string, len(groups))
	for i, g := range groups {
		names[i] = fmt.Sprintf("%d. %s", i+1, stringValue(g, "canonical_name"))
	}
	return names
}

func sameMembers(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	left := append([]string(nil), a...)
	right := append([]string(nil), b...)
	sort.Strings(left)
	sort.Strings(right)
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func (e *editor) sourceEntityIDs() []string {
	seen := map[string]bool{}
	for _, g := range e.groups {
		for _, id := range stringList(g["source_entity_ids"]) {
			seen[id] = true
		}
	}
	for _, ev := range e.base.Evidence {
		if strings.HasPrefix(ev.ID, "entity-") {
			seen[ev.ID] = true
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (e *editor) chooseEvidence(title string, selected []string, done func([]string)) {
	ids := e.base.AllowedEvidence
	if len(ids) == 0 {
		for _, ev := range e.base.Evidence {
			ids = append(ids, ev.ID)
		}
	}
	e.chooseValues(title, ids, selected, done)
}

func (e *editor) chooseValues(title string, values, selected []string, done func([]string)) {
	if len(values) == 0 {
		e.screen.error(fmt.Errorf("no selectable source IDs available"))
		return
	}
	chosen := map[string]bool{}
	for _, v := range selected {
		chosen[v] = true
	}
	f := tview.NewForm().SetItemPadding(0)
	f.SetBorder(true).SetTitle(title)
	for _, v := range values {
		id := v
		f.AddCheckbox(id, chosen[id], func(on bool) { chosen[id] = on })
	}
	f.AddButton("Use selected", func() {
		result := []string{}
		for _, v := range values {
			if chosen[v] {
				result = append(result, v)
			}
		}
		e.screen.pages.RemovePage("picker")
		e.screen.page = "editor"
		done(result)
	})
	f.AddButton("Cancel", func() { e.screen.pages.RemovePage("picker"); e.screen.page = "editor"; e.screen.app.SetFocus(e.form) })
	e.screen.showPage("picker", centered(f, 76, 20), f)
}

func (e *editor) payload() (json.RawMessage, error) {
	if isIdentity(e.base.Kind) {
		return json.Marshal(e.groups)
	}
	if e.base.Kind == "scene_card" {
		record := make(map[string]any, len(e.record))
		for key, value := range e.record {
			record[key] = value
		}
		claims, _ := e.record["claims"].([]any)
		kept := []any{}
		for _, v := range claims {
			if m, ok := v.(map[string]any); ok && strings.TrimSpace(stringValue(m, "statement")) != "" {
				kept = append(kept, m)
			}
		}
		record["claims"] = kept
		return json.Marshal(record)
	}
	return json.Marshal(e.record)
}

func (e *editor) save() {
	payload, err := e.payload()
	if err != nil {
		e.screen.error(err)
		return
	}
	if err := e.screen.backend.SaveDraft(e.screen.ctx, e.base.ID, payload, e.base.BaseHash, e.base.Revision); err != nil {
		e.screen.error(err)
		return
	}
	e.screen.editor = nil
	e.screen.closePage()
	if err := e.screen.refresh(e.base.ID); err != nil {
		e.screen.error(err)
	}
}

func (e *editor) cancel() {
	payload, _ := e.payload()
	var a, b any
	_ = json.Unmarshal(payload, &a)
	_ = json.Unmarshal([]byte(e.before), &b)
	ac, _ := json.Marshal(a)
	bc, _ := json.Marshal(b)
	if string(ac) == string(bc) {
		e.leave()
		return
	}
	modal := tview.NewModal().SetText("Discard unsaved changes?").AddButtons([]string{"Discard", "Keep editing"}).SetDoneFunc(func(_ int, label string) {
		e.screen.pages.RemovePage("discard")
		e.screen.page = "editor"
		if label == "Discard" {
			e.leave()
		} else {
			e.screen.app.SetFocus(e.form)
		}
	})
	e.screen.showPage("discard", modal, modal)
}

func (e *editor) leave() { e.screen.editor = nil; e.screen.closePage() }

// editorInput is called by the application input capture before widget handling.
func (s *screen) editorInput(ev *tcell.EventKey) *tcell.EventKey {
	if s.page == "editor" && s.editor != nil {
		if ev.Key() == tcell.KeyEscape {
			s.editor.cancel()
			return nil
		}
		if ev.Key() == tcell.KeyCtrlS {
			s.editor.save()
			return nil
		}
	}
	return ev
}
