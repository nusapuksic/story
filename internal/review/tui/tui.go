package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type screen struct {
	ctx                context.Context
	backend            Backend
	opts               Options
	app                *tview.Application
	pages              *tview.Pages
	queue              *tview.List
	detail             *tview.TextView
	header             *tview.TextView
	footer             *tview.TextView
	items              []Item
	identityCount      int
	identityCountKnown bool
	current            Detail
	filter             int
	page               string
	editor             *editor
}

// Run opens the author review queue. All writes are explicitly initiated by the
// author; opening or navigating the UI never invokes a model or changes data.
func Run(ctx context.Context, backend Backend, opts Options) error {
	if backend == nil {
		return fmt.Errorf("review TUI: nil backend")
	}
	s := &screen{ctx: ctx, backend: backend, opts: opts, app: tview.NewApplication(), page: "main"}
	s.app.EnableMouse(true).EnablePaste(true)
	s.pages = tview.NewPages()
	s.header = tview.NewTextView().SetDynamicColors(true)
	s.footer = tview.NewTextView().SetDynamicColors(true)
	s.queue = tview.NewList().ShowSecondaryText(true).SetHighlightFullLine(true)
	s.queue.SetBorder(true).SetTitle("Review queue")
	s.detail = tview.NewTextView().SetDynamicColors(true).SetScrollable(true).SetWrap(true)
	s.detail.SetBorder(true).SetTitle("Result and source")
	s.queue.SetChangedFunc(func(index int, _, _ string, _ rune) { s.selectIndex(index) })
	s.queue.SetSelectedFunc(func(index int, _, _ string, _ rune) { s.selectIndex(index); s.app.SetFocus(s.detail) })
	body := tview.NewFlex().AddItem(s.queue, 34, 1, true).AddItem(s.detail, 0, 2, false)
	main := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(s.header, 4, 0, false).AddItem(body, 0, 1, true).AddItem(s.footer, 2, 0, false)
	s.pages.AddPage("main", main, true, true)
	s.app.SetRoot(s.pages, true).SetFocus(s.queue)
	s.app.SetInputCapture(s.input)
	if err := s.refresh(""); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			s.app.Stop()
		case <-done:
		}
	}()
	err := s.app.Run()
	close(done)
	return err
}

func (s *screen) refresh(selected string) error {
	items, err := s.backend.List(s.ctx)
	if err != nil {
		return err
	}
	s.items = append(s.items[:0], items...)
	s.identityCount = 0
	s.identityCountKnown = false
	for _, item := range s.items {
		if item.Kind != "character_identities" && item.Kind != "identity" {
			continue
		}
		detail, err := s.backend.Show(s.ctx, item.ID)
		if err == nil {
			s.identityCount += countIdentityRecords(detail.Effective)
			s.identityCountKnown = true
		}
	}
	sort.SliceStable(s.items, func(i, j int) bool {
		if s.items[i].Priority != s.items[j].Priority {
			return s.items[i].Priority < s.items[j].Priority
		}
		return s.items[i].ID < s.items[j].ID
	})
	s.queue.Clear()
	selectedIndex := 0
	for _, item := range s.items {
		if !s.visible(item) {
			continue
		}
		idx := s.queue.GetItemCount()
		if item.ID == selected {
			selectedIndex = idx
		}
		label := item.Title
		if label == "" {
			label = item.ID
		}
		flags := strings.Join(item.Flags, ", ")
		secondary := strings.TrimSpace(strings.Join([]string{item.Kind, item.Status, flags, item.Subtitle}, "  ·  "))
		s.queue.AddItem(label, secondary, 0, nil)
	}
	s.header.SetText(s.headerText())
	s.footer.SetText("[yellow]Enter/Tab[-] inspect  [yellow]e[-] edit  [yellow]a[-] accept  [yellow]r[-] reject  [yellow]n[-] note  [yellow]u[-] undo\n[yellow]f[-] filter  [yellow]?[-] help  [yellow]q[-] quit")
	if s.queue.GetItemCount() == 0 {
		s.current = Detail{}
		s.detail.SetText("No records in this filter. Press f to change it.")
		return nil
	}
	s.queue.SetCurrentItem(selectedIndex)
	s.selectIndex(selectedIndex)
	return nil
}

func (s *screen) headerText() string {
	counts := map[string]int{}
	types := map[string]int{}
	fallback, needsReview := 0, 0
	for _, it := range s.items {
		counts[it.Status]++
		types[it.Kind]++
		for _, flag := range it.Flags {
			flag = strings.ToLower(flag)
			if strings.Contains(flag, "fallback") {
				fallback++
				break
			}
		}
		for _, flag := range it.Flags {
			if strings.Contains(strings.ToLower(flag), "needs review") {
				needsReview++
				break
			}
		}
	}
	name := s.opts.ProjectName
	if name == "" {
		name = "Story review"
	}
	last := s.opts.LastCompile
	if last == "" {
		last = "unknown"
	}
	summaries := types["chapter_summary"] + types["book_summary"]
	identities := s.identityCount
	if !s.identityCountKnown {
		identities = types["character_identities"] + types["identity"]
	}
	identityLabel := "identities"
	if identities == 1 {
		identityLabel = "identity"
	}
	return fmt.Sprintf("[::b]%s[-]  |  Last compile: %s\nResults: %d cards  %d summaries  %d %s\nUrgent: fallback %d  |  needs review %d\nReview: unreviewed %d  |  draft %d  |  accepted %d  |  rejected %d  |  %s",
		tview.Escape(name), tview.Escape(last), types["scene_card"], summaries, identities, identityLabel, fallback, needsReview, counts["unreviewed"], counts["draft"], counts["accepted"], counts["rejected"], []string{"open", "all", "accepted"}[s.filter])
}

func countIdentityRecords(raw json.RawMessage) int {
	var records []json.RawMessage
	if json.Unmarshal(raw, &records) != nil {
		return 0
	}
	return len(records)
}

func (s *screen) visible(it Item) bool {
	switch s.filter {
	case 0:
		return it.Status != "accepted"
	case 2:
		return it.Status == "accepted"
	default:
		return true
	}
}

func (s *screen) selectedItem(index int) (Item, bool) {
	for _, it := range s.items {
		if !s.visible(it) {
			continue
		}
		if index == 0 {
			return it, true
		}
		index--
	}
	return Item{}, false
}

func (s *screen) selectIndex(index int) {
	it, ok := s.selectedItem(index)
	if !ok {
		return
	}
	d, err := s.backend.Show(s.ctx, it.ID)
	if err != nil {
		s.detail.SetText("Unable to load " + tview.Escape(it.ID) + ": " + tview.Escape(err.Error()))
		return
	}
	s.current = d
	s.detail.SetText(renderDetail(d))
	s.detail.ScrollToBeginning()
}

func (s *screen) input(ev *tcell.EventKey) *tcell.EventKey {
	if ev.Key() == tcell.KeyCtrlC {
		if s.page == "editor" && s.editor != nil {
			s.editor.cancel()
			return nil
		}
		s.app.Stop()
		return nil
	}
	if s.page == "editor" {
		return s.editorInput(ev)
	}
	if s.page != "main" {
		return ev
	}
	switch ev.Key() {
	case tcell.KeyTAB:
		if s.app.GetFocus() == s.queue {
			s.app.SetFocus(s.detail)
		} else {
			s.app.SetFocus(s.queue)
		}
		return nil
	}
	switch ev.Rune() {
	case 'q':
		s.app.Stop()
		return nil
	case 'f':
		id := s.current.ID
		s.filter = (s.filter + 1) % 3
		if err := s.refresh(id); err != nil {
			s.error(err)
		}
		return nil
	case '?':
		s.help()
		return nil
	case 'e':
		s.openEditor()
		return nil
	case 'a':
		s.mutate("accept")
		return nil
	case 'r':
		s.promptNote("Reject record", "reject")
		return nil
	case 'n':
		s.promptNote("Add note", "note")
		return nil
	case 'u':
		s.confirmUndo()
		return nil
	}
	return ev
}

func (s *screen) mutate(action string) {
	d := s.current
	if d.ID == "" {
		return
	}
	var err error
	switch action {
	case "accept":
		err = s.backend.Accept(s.ctx, d.ID, "", d.BaseHash, d.Revision)
	case "undo":
		err = s.backend.Undo(s.ctx, d.ID, d.BaseHash, d.Revision)
	}
	if err != nil {
		s.error(err)
		return
	}
	if err := s.refresh(d.ID); err != nil {
		s.error(err)
	}
}

func (s *screen) promptNote(title, action string) {
	d := s.current
	if d.ID == "" {
		return
	}
	form := tview.NewForm()
	form.SetBorder(true).SetTitle(title)
	form.AddTextArea("Note", "", 54, 5, 0, nil)
	form.AddButton("Save", func() {
		note := form.GetFormItemByLabel("Note").(*tview.TextArea).GetText()
		var err error
		if action == "reject" {
			err = s.backend.Reject(s.ctx, d.ID, note, d.BaseHash, d.Revision)
		} else {
			err = s.backend.Note(s.ctx, d.ID, note, d.BaseHash, d.Revision)
		}
		if err != nil {
			s.error(err)
			return
		}
		s.closePage()
		if err := s.refresh(d.ID); err != nil {
			s.error(err)
		}
	})
	form.AddButton("Cancel", s.closePage)
	s.showPage("note", centered(form, 68, 13), form)
}

func (s *screen) confirmUndo() {
	if s.current.ID == "" {
		return
	}
	modal := tview.NewModal().SetText("Undo the latest review action? The journal history remains available.").AddButtons([]string{"Undo", "Cancel"}).SetDoneFunc(func(_ int, label string) {
		s.closePage()
		if label == "Undo" {
			s.mutate("undo")
		}
	})
	s.showPage("confirm", modal, modal)
}

func (s *screen) help() {
	modal := tview.NewModal().SetText("Review the generated and effective values beside source paragraphs.\n\nEdit opens field forms. Save creates a draft; press a separately to accept. Source IDs and generation metadata are fixed. A conflicting compile requires a refresh.\n\nUse Tab to switch queue and detail, f to change the queue filter, and Ctrl-C to exit.").AddButtons([]string{"Close"}).SetDoneFunc(func(_ int, _ string) { s.closePage() })
	s.showPage("help", modal, modal)
}

func (s *screen) error(err error) {
	modal := tview.NewModal().SetText(err.Error()).AddButtons([]string{"Close"}).SetDoneFunc(func(_ int, _ string) { s.closePage() })
	s.showPage("error", modal, modal)
}

func (s *screen) showPage(name string, p, focus tview.Primitive) {
	s.page = name
	s.pages.AddPage(name, p, true, true)
	s.app.SetFocus(focus)
}

func (s *screen) closePage() {
	s.pages.RemovePage(s.page)
	if s.editor != nil {
		s.page = "editor"
		s.app.SetFocus(s.editor.form)
		return
	}
	s.page = "main"
	s.app.SetFocus(s.queue)
}

func centered(p tview.Primitive, width, height int) tview.Primitive {
	return tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().AddItem(nil, 0, 1, false).AddItem(p, width, 0, true).AddItem(nil, 0, 1, false), height, 0, true).
		AddItem(nil, 0, 1, false)
}
