package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/review"
	"github.com/nusapuksic/story/internal/review/tui"
	"github.com/nusapuksic/story/internal/store"
)

func newReviewCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "review",
		Short: "Review and correct compiled story records",
		Long:  "Open an author review queue for scene cards, summaries, and character identities. Review does not call a model or edit manuscript prose.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if flags.jsonOut {
				return fmt.Errorf("interactive review cannot use --json; use 'story review list --json' instead: %w", errInvalidArguments)
			}
			if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
				return fmt.Errorf("review needs an interactive terminal; use 'story review list' or 'story review show <target>': %w", errInvalidArguments)
			}
			p, service, err := openReviewService()
			if err != nil {
				return err
			}
			return tui.Run(cmd.Context(), reviewBackend{service: service}, tui.Options{ProjectName: p.Config.Title, LastCompile: latestCompileRun(p)})
		},
	}
	cmd.AddCommand(newReviewListCmd(), newReviewShowCmd(), newReviewDecisionCmd("accept"), newReviewDecisionCmd("reject"), newReviewDecisionCmd("undo"), newReviewDecisionCmd("note"), newReviewEditCmd(), newReviewSupersedeCmd())
	return cmd
}

func openReviewService() (*project.Project, *review.Service, error) {
	p, err := openProject()
	if err != nil {
		return nil, nil, err
	}
	st, err := openIndex(p)
	if err != nil {
		return nil, nil, err
	}
	if err := st.Close(); err != nil {
		return nil, nil, err
	}
	return p, review.Open(p), nil
}

func newReviewListCmd() *cobra.Command {
	var status, recordType, chapter, entity string
	cmd := &cobra.Command{Use: "list", Short: "List current review targets", Args: cobra.NoArgs, RunE: func(_ *cobra.Command, _ []string) error {
		_, service, err := openReviewService()
		if err != nil {
			return err
		}
		items, err := service.List()
		if err != nil {
			return err
		}
		filtered := make([]review.Item, 0, len(items))
		for _, item := range items {
			if status != "" && item.Status != status {
				continue
			}
			if recordType != "" && item.Type != recordType {
				continue
			}
			if chapter != "" && !reviewItemInChapter(item, chapter) {
				continue
			}
			if entity != "" && !strings.Contains(string(item.Effective), entity) {
				continue
			}
			filtered = append(filtered, item)
		}
		if flags.jsonOut {
			return printJSON(filtered)
		}
		if len(filtered) == 0 {
			info("No review targets found.")
			return nil
		}
		for _, item := range filtered {
			label := reviewItemLabel(item)
			info("%-48s %-12s %s", item.Target, item.Status, label)
		}
		return nil
	}}
	cmd.Flags().StringVar(&status, "status", "", "filter by review status")
	cmd.Flags().StringVar(&recordType, "type", "", "filter by record type")
	cmd.Flags().StringVar(&chapter, "chapter", "", "filter by chapter ID")
	cmd.Flags().StringVar(&entity, "entity", "", "filter by entity ID")
	return cmd
}

func newReviewShowCmd() *cobra.Command {
	return &cobra.Command{Use: "show <target>", Short: "Show a record, its review history, and source evidence", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		_, service, err := openReviewService()
		if err != nil {
			return err
		}
		item, err := service.Show(args[0])
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(item)
		}
		info("Target: %s", item.Target)
		info("Status: %s", item.Status)
		if item.Stale {
			info("Previous review is stale; inspect the new generated version before deciding.")
		}
		info("Generated:\n%s", prettyReviewJSON(item.Base))
		if string(item.Base) != string(item.Effective) {
			info("Current draft or correction:\n%s", prettyReviewJSON(item.Effective))
		}
		if len(item.Paragraphs) > 0 {
			info("Source paragraphs:")
			for _, p := range item.Paragraphs {
				info("  %s: %s", p.ID, p.Text)
			}
		}
		if len(item.History) > 0 {
			info("Review history:")
			for _, event := range item.History {
				info("  %s %s %s", event.Timestamp, event.Action, event.Note)
			}
		}
		return nil
	}}
}

func newReviewDecisionCmd(action string) *cobra.Command {
	var note string
	cmd := &cobra.Command{Use: action + " <target>", Short: strings.ToUpper(action[:1]) + action[1:] + " a reviewed record", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		_, service, err := openReviewService()
		if err != nil {
			return err
		}
		item, err := service.Show(args[0])
		if err != nil {
			return err
		}
		updated, err := service.Decide(args[0], action, item.BaseHash, item.Revision, note)
		if err != nil {
			return err
		}
		return printReviewMutation(updated)
	}}
	cmd.Flags().StringVar(&note, "note", "", "author note saved with the review action")
	return cmd
}

func newReviewEditCmd() *cobra.Command {
	var file, note string
	cmd := &cobra.Command{Use: "edit <target>", Short: "Save a corrected record as a draft from a JSON file", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		if file == "" {
			return fmt.Errorf("--file is required: %w", errInvalidArguments)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if !json.Valid(data) {
			return fmt.Errorf("%s is not valid JSON: %w", file, errInvalidArguments)
		}
		_, service, err := openReviewService()
		if err != nil {
			return err
		}
		item, err := service.Show(args[0])
		if err != nil {
			return err
		}
		updated, err := service.Save(args[0], data, item.BaseHash, item.Revision, note)
		if err != nil {
			return err
		}
		return printReviewMutation(updated)
	}}
	cmd.Flags().StringVar(&file, "file", "", "JSON file containing the corrected complete record")
	cmd.Flags().StringVar(&note, "note", "", "author note saved with the draft")
	return cmd
}

func newReviewSupersedeCmd() *cobra.Command {
	var note string
	cmd := &cobra.Command{Use: "supersede <old-target> <new-target>", Short: "Mark a record as replaced by another review target", Args: cobra.ExactArgs(2), RunE: func(_ *cobra.Command, args []string) error {
		_, service, err := openReviewService()
		if err != nil {
			return err
		}
		item, err := service.Show(args[0])
		if err != nil {
			return err
		}
		updated, err := service.Supersede(args[0], args[1], item.BaseHash, item.Revision, note)
		if err != nil {
			return err
		}
		return printReviewMutation(updated)
	}}
	cmd.Flags().StringVar(&note, "note", "", "reason for superseding the old target")
	return cmd
}

func printReviewMutation(item review.Item) error {
	if flags.jsonOut {
		return printJSON(item)
	}
	info("%s: %s", item.Target, item.Status)
	return nil
}

func prettyReviewJSON(raw json.RawMessage) string {
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		return string(raw)
	}
	return out.String()
}

func reviewItemLabel(item review.Item) string {
	var record struct {
		Title         string `json:"title"`
		Summary       string `json:"summary"`
		CanonicalName string `json:"canonical_name"`
		ChapterTitle  string `json:"chapter_title"`
	}
	_ = json.Unmarshal(item.Effective, &record)
	for _, value := range []string{record.Title, record.ChapterTitle, record.CanonicalName, record.Summary} {
		if value != "" {
			return truncate(value, 80)
		}
	}
	if item.Type == "character_identities" {
		return "Character identities"
	}
	return item.Type
}

func reviewItemInChapter(item review.Item, chapter string) bool {
	if item.ChapterID == chapter {
		return true
	}
	if item.Target == "chapter_summary:"+chapter {
		return true
	}
	for _, p := range item.Paragraphs {
		if p.ChapterID == chapter {
			return true
		}
	}
	return false
}

func latestCompileRun(p *project.Project) string {
	dir := p.Path(project.RunsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	type candidate struct {
		name     string
		modified int64
	}
	var runs []candidate
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "compile-") {
			continue
		}
		path := filepath.Join(dir, entry.Name(), "summary.json")
		stat, err := os.Stat(path)
		if err != nil {
			continue
		}
		runs = append(runs, candidate{entry.Name(), stat.ModTime().UnixNano()})
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].modified > runs[j].modified })
	if len(runs) == 0 {
		return ""
	}
	return runs[0].name
}

type reviewBackend struct{ service *review.Service }

func (b reviewBackend) List(_ context.Context) ([]tui.Item, error) {
	items, err := b.service.List()
	if err != nil {
		return nil, err
	}
	out := make([]tui.Item, 0, len(items))
	for _, item := range items {
		out = append(out, reviewQueueItem(item))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority == out[j].Priority {
			return out[i].ID < out[j].ID
		}
		return out[i].Priority < out[j].Priority
	})
	return out, nil
}

func (b reviewBackend) Show(_ context.Context, target string) (tui.Detail, error) {
	item, err := b.service.Show(target)
	if err != nil {
		return tui.Detail{}, err
	}
	queueItem := reviewQueueItem(item)
	detail := tui.Detail{Item: queueItem, BaseHash: item.BaseHash, Revision: item.Revision, Generated: item.Base, Effective: item.Effective}
	for _, p := range item.Paragraphs {
		detail.Evidence = append(detail.Evidence, tui.Evidence{ID: p.ID, Text: p.Text})
		detail.AllowedEvidence = append(detail.AllowedEvidence, p.ID)
	}
	for _, event := range item.History {
		detail.History = append(detail.History, fmt.Sprintf("%s  %s  %s", event.Timestamp, event.Action, event.Note))
	}
	if item.Type == "character_identities" {
		if err := addIdentitySourceContext(b.service.Project, item.Effective, &detail); err != nil {
			return tui.Detail{}, err
		}
	}
	var card struct {
		Recovery *struct {
			Action string `json:"action"`
			Reason string `json:"reason"`
		} `json:"recovery"`
		Verification *struct {
			DecisionStatus string `json:"decision_status"`
			NeedsReview    bool   `json:"needs_review"`
		} `json:"verification"`
	}
	_ = json.Unmarshal(item.Base, &card)
	if card.Recovery != nil {
		detail.Recovery = card.Recovery.Action + ": " + card.Recovery.Reason
	}
	if card.Verification != nil {
		detail.Verification = card.Verification.DecisionStatus
		if card.Verification.NeedsReview {
			detail.Verification += " (needs review)"
		}
	}
	detail.Dependencies = reviewRefreshCommands(item)
	return detail, nil
}

func reviewRefreshCommands(item review.Item) []string {
	if item.Stale {
		return []string{"Review this record against its new generated version"}
	}
	if string(item.Base) == string(item.Effective) {
		return nil
	}
	switch item.Type {
	case "scene_card":
		commands := []string{}
		if reviewedCardNeedsEntityRefresh(item, time.Time{}) {
			commands = append(commands,
				"story compile --layer entities --chapter "+item.ChapterID+" --force",
				"story compile --layer character-identities --force",
				"story compile principals --force")
		}
		return append(commands, "story compile --layer summaries --force")
	case "chapter_summary", "character_identities":
		if item.Type == "character_identities" {
			return []string{"story compile principals --force", "story compile --layer summaries --force"}
		}
		return []string{"story compile --layer summaries --force"}
	default:
		return nil
	}
}

func addIdentitySourceContext(p *project.Project, raw json.RawMessage, detail *tui.Detail) error {
	var groups []struct {
		SourceEntityIDs []string `json:"source_entity_ids"`
	}
	if err := json.Unmarshal(raw, &groups); err != nil {
		return err
	}
	st, err := store.OpenReadOnly(p.Path(project.IndexPath))
	if err != nil {
		return err
	}
	defer st.Close()
	seen := map[string]bool{}
	for _, group := range groups {
		for _, id := range group.SourceEntityIDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			entity, err := st.InspectEntity(id)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					detail.Evidence = append(detail.Evidence, tui.Evidence{ID: id, Text: "Source entity is absent from the current snapshot; refresh character identities."})
					continue
				}
				return fmt.Errorf("identity source entity %s: %w", id, err)
			}
			label := entity.CanonicalName
			if len(entity.Aliases) > 0 {
				label += " (aliases: " + strings.Join(entity.Aliases, ", ") + ")"
			}
			occurrences, err := st.OccurrencesForEntity(id, "", 4)
			if err != nil {
				return err
			}
			context := make([]string, 0, len(occurrences))
			for _, occurrence := range occurrences {
				entry := occurrence.ChapterID + "/" + occurrence.SceneID
				if card, err := st.InspectSceneCard(occurrence.SceneID); err == nil {
					entry += ": " + card.Title + " — " + truncate(card.Summary, 120)
				}
				context = append(context, entry)
			}
			detail.Evidence = append(detail.Evidence, tui.Evidence{ID: id, Text: label, Context: strings.Join(context, "\n")})
		}
	}
	return nil
}

func (b reviewBackend) SaveDraft(_ context.Context, target string, payload json.RawMessage, baseHash, revision string) error {
	_, err := b.service.Save(target, payload, baseHash, revision, "")
	return err
}
func (b reviewBackend) Accept(_ context.Context, target, note, baseHash, revision string) error {
	_, err := b.service.Decide(target, "accept", baseHash, revision, note)
	return err
}
func (b reviewBackend) Reject(_ context.Context, target, note, baseHash, revision string) error {
	_, err := b.service.Decide(target, "reject", baseHash, revision, note)
	return err
}
func (b reviewBackend) Note(_ context.Context, target, note, baseHash, revision string) error {
	_, err := b.service.Decide(target, "note", baseHash, revision, note)
	return err
}
func (b reviewBackend) Undo(_ context.Context, target, baseHash, revision string) error {
	_, err := b.service.Decide(target, "undo", baseHash, revision, "")
	return err
}

func reviewQueueItem(item review.Item) tui.Item {
	q := tui.Item{ID: item.Target, Kind: item.Type, Title: reviewItemLabel(item), Status: item.Status}
	var provenance struct {
		Generation struct {
			RunID string `json:"run_id"`
			Model string `json:"model"`
		} `json:"generation"`
		Recovery *struct {
			Action string `json:"action"`
		} `json:"recovery"`
		Verification *struct {
			NeedsReview bool `json:"needs_review"`
		} `json:"verification"`
	}
	_ = json.Unmarshal(item.Base, &provenance)
	q.RunID, q.Model = provenance.Generation.RunID, provenance.Generation.Model
	q.Priority = 40
	if item.Status == "accepted" {
		q.Priority = 90
	}
	if item.Status == "rejected" {
		q.Priority = 5
	}
	if item.Stale {
		q.Priority = 10
		q.Flags = append(q.Flags, "stale")
	}
	if provenance.Recovery != nil {
		q.Flags = append(q.Flags, provenance.Recovery.Action)
		if provenance.Recovery.Action == "fallback" {
			q.Priority = 0
		}
	}
	if provenance.Verification != nil && provenance.Verification.NeedsReview {
		q.Flags = append(q.Flags, "needs review")
		if q.Priority > 15 {
			q.Priority = 15
		}
	}
	q.Subtitle = item.ChapterID
	return q
}

var _ tui.Backend = reviewBackend{}
