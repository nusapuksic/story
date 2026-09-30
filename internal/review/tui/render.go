package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rivo/tview"
)

func renderDetail(d Detail) string {
	var b strings.Builder
	line := func(label, value string) {
		if strings.TrimSpace(value) != "" {
			fmt.Fprintf(&b, "[yellow]%s[-] %s\n", label, tview.Escape(value))
		}
	}
	fmt.Fprintf(&b, "[::b]%s[-]  [%s]\n", tview.Escape(d.Title), tview.Escape(d.Status))
	line("Target:", d.ID)
	line("Run:", d.RunID)
	line("Model:", d.Model)
	line("Flags:", strings.Join(d.Flags, ", "))
	line("Recovery:", d.Recovery)
	line("Verification:", d.Verification)
	line("Needs refresh:", strings.Join(d.Dependencies, ", "))
	b.WriteString("\n[green::b]Effective value[-]\n")
	writeRecord(&b, d.Kind, d.Effective)
	if string(d.Generated) != string(d.Effective) {
		b.WriteString("\n[blue::b]Original generated value[-]\n")
		writeRecord(&b, d.Kind, d.Generated)
	}
	if len(d.Evidence) > 0 {
		b.WriteString("\n[cyan::b]Source paragraphs and context[-]\n")
		for _, e := range d.Evidence {
			fmt.Fprintf(&b, "[yellow]%s[-] %s\n", tview.Escape(e.ID), tview.Escape(e.Text))
			if e.Context != "" {
				fmt.Fprintf(&b, "  [gray]%s[-]\n", tview.Escape(e.Context))
			}
		}
	}
	if len(d.History) > 0 {
		b.WriteString("\n[gray::b]Review history[-]\n")
		for _, h := range d.History {
			fmt.Fprintf(&b, "  %s\n", tview.Escape(h))
		}
	}
	return b.String()
}

func writeRecord(b *strings.Builder, kind string, raw json.RawMessage) {
	if len(raw) == 0 {
		b.WriteString("No record.\n")
		return
	}
	if kind == "character_identities" || kind == "identity" {
		var rows []map[string]any
		if json.Unmarshal(raw, &rows) == nil {
			for _, row := range rows {
				fmt.Fprintf(b, "[::b]%s[-]  %s\n", tview.Escape(stringValue(row, "canonical_name")), tview.Escape(stringValue(row, "character_id")))
				writeField(b, row, "aliases", "Aliases")
				writeField(b, row, "source_entity_ids", "Source entities")
				writeField(b, row, "variants", "Variants")
				b.WriteString("\n")
			}
			return
		}
	}
	var rec map[string]any
	if json.Unmarshal(raw, &rec) != nil {
		fmt.Fprintf(b, "%s\n", tview.Escape(string(raw)))
		return
	}
	if kind == "scene_card" {
		for _, f := range [][2]string{{"title", "Title"}, {"summary", "Summary"}, {"pov", "POV"}, {"participants", "Participants"}, {"entities", "Entities"}, {"locations", "Locations"}, {"themes", "Themes"}, {"unresolved", "Unresolved threads"}} {
			writeField(b, rec, f[0], f[1])
		}
		if claims, ok := rec["claims"].([]any); ok {
			b.WriteString("[yellow]Claims and citations[-]\n")
			for i, c := range claims {
				cm, _ := c.(map[string]any)
				fmt.Fprintf(b, "  %d. %s\n", i+1, tview.Escape(stringValue(cm, "statement")))
				fmt.Fprintf(b, "     paragraphs: %s\n", tview.Escape(valueString(cm["evidence"])))
			}
		}
	} else {
		for _, f := range [][2]string{{"chapter_title", "Chapter"}, {"summary", "Summary"}, {"themes", "Themes"}, {"unresolved", "Unresolved threads"}, {"evidence", "Evidence paragraphs"}, {"source_records", "Upstream records"}, {"character_final_states", "Final character states"}} {
			writeField(b, rec, f[0], f[1])
		}
	}
}

func writeField(b *strings.Builder, rec map[string]any, key, label string) {
	v := valueString(rec[key])
	if v != "" {
		fmt.Fprintf(b, "[yellow]%s[-] %s\n", label+":", tview.Escape(v))
	}
}

func valueString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []any:
		parts := make([]string, 0, len(x))
		for _, y := range x {
			parts = append(parts, valueString(y))
		}
		return strings.Join(parts, ", ")
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func stringValue(rec map[string]any, key string) string { v, _ := rec[key].(string); return v }
