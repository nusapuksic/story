package main

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/legacyanalysis"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/store"
)

func newCompileCmd() *cobra.Command {
	var (
		layer         string
		goal          string
		chapterID     string
		all           bool
		plan          bool
		resume        string
		force         bool
		authorContext bool
		expandScope   bool
	)
	cmd := &cobra.Command{
		Use:   "compile",
		Short: "Plan and issue explicit host-agent analysis work",
		Long:  "Compile prepares deterministic, durable work for the host agent. Story never contacts a model; use story tasks next and submit to complete the loop.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAgentCompileOptions(goal, layer, chapterID, all, plan, resume, force, authorContext, expandScope)
		},
	}
	cmd.Flags().StringVar(&goal, "goal", "", "analysis goal: scene-analysis, chapter-summary, book-summary, character-map, role-analysis, or semantic-review")
	cmd.Flags().StringVar(&layer, "layer", "", "lower-level analysis layer selection")
	cmd.Flags().StringVar(&chapterID, "chapter", "", "restrict a goal or layer to one chapter")
	cmd.Flags().BoolVar(&all, "all", false, "request the complete supported analysis pipeline")
	cmd.Flags().BoolVar(&plan, "plan", false, "preview required work without creating a run")
	cmd.Flags().StringVar(&resume, "resume", "", "resume an explicit durable run ID")
	cmd.Flags().BoolVar(&force, "force", false, "create a fresh request for the selected closure")
	cmd.Flags().BoolVar(&authorContext, "author-context", false, "bind this run to the current author-context journal signature")
	cmd.Flags().BoolVar(&expandScope, "expand-scope", false, "explicitly allow whole-book prerequisites for a chapter-scoped book goal")
	cmd.AddCommand(newCompileStatusCmd(), newCompilePrincipalsCmd())
	return cmd
}

type singleSceneChapterHint struct {
	ChapterID             string `json:"chapter_id"`
	SceneID               string `json:"scene_id"`
	Paragraphs            int    `json:"paragraphs"`
	BreakAfterParagraphID string `json:"break_after_paragraph_id,omitempty"`
}

const minParagraphsForSingleSceneStatusHint = 6

func indexedSingleSceneChapterHints(st *store.Store) ([]singleSceneChapterHint, error) {
	chapters, err := st.AllChapters()
	if err != nil {
		return nil, err
	}
	hints := []singleSceneChapterHint{}
	for _, ch := range chapters {
		scenes, err := st.ScenesByChapter(ch.ID)
		if err != nil {
			return nil, err
		}
		if len(scenes) != 1 {
			continue
		}
		paragraphs, err := st.ParagraphsByChapter(ch.ID)
		if err != nil {
			return nil, err
		}
		if len(paragraphs) < minParagraphsForSingleSceneStatusHint {
			continue
		}
		sc := scenes[0]
		if sc.ParagraphStart != paragraphs[0].ID || sc.ParagraphEnd != paragraphs[len(paragraphs)-1].ID {
			continue
		}
		hints = append(hints, singleSceneChapterHint{
			ChapterID:             ch.ID,
			SceneID:               sc.ID,
			Paragraphs:            len(paragraphs),
			BreakAfterParagraphID: paragraphs[len(paragraphs)/2-1].ID,
		})
	}
	return hints, nil
}

func printSingleSceneChapterHints(hints []singleSceneChapterHint) {
	if len(hints) == 0 {
		return
	}
	info("Chapters with one full-chapter scene:")
	for _, hint := range hints {
		info("  %s (%d paragraphs, scene %s): consider adding an explicit scene break near the midpoint, for example after paragraph %s", hint.ChapterID, hint.Paragraphs, hint.SceneID, hint.BreakAfterParagraphID)
	}
	info("Recreate scenes after editing with:")
	for _, hint := range hints {
		info("  story compile --layer scenes --chapter %s --force", hint.ChapterID)
	}
}

func indexedSceneCardRecoveryEvents(st *store.Store) ([]legacyanalysis.SceneCardRecoveryEvent, error) {
	scenes, err := st.AllScenes()
	if err != nil {
		return nil, err
	}
	chapterByScene := make(map[string]string, len(scenes))
	for _, sc := range scenes {
		chapterByScene[sc.ID] = sc.ChapterID
	}

	cards, err := st.AllSceneCards()
	if err != nil {
		return nil, err
	}
	events := []legacyanalysis.SceneCardRecoveryEvent{}
	for _, card := range cards {
		if strings.TrimSpace(card.RawJSON) == "" {
			continue
		}
		var raw struct {
			Recovery *legacyanalysis.SceneCardRecovery `json:"recovery"`
		}
		if err := json.Unmarshal([]byte(card.RawJSON), &raw); err != nil || raw.Recovery == nil {
			continue
		}
		events = append(events, legacyanalysis.SceneCardRecoveryEvent{
			SceneID:   card.SceneID,
			ChapterID: chapterByScene[card.SceneID],
			Action:    raw.Recovery.Action,
			Attempts:  raw.Recovery.Attempts,
			Reason:    raw.Recovery.Reason,
		})
	}
	return events, nil
}

func sceneCardRecoveryActionCount(events []legacyanalysis.SceneCardRecoveryEvent, action string) int {
	count := 0
	for _, event := range events {
		if event.Action == action {
			count++
		}
	}
	return count
}

func printSceneCardRecoveryHints(events []legacyanalysis.SceneCardRecoveryEvent) {
	if len(events) == 0 {
		return
	}
	info("Recovered scene cards:")
	for _, event := range events {
		info("  %s (%s): %s", event.SceneID, event.ChapterID, sceneCardRecoveryHint(event.Action))
	}
	info("Regenerate affected chapter(s) with:")
	for _, chapterID := range uniqueRecoveryChapters(events) {
		info("  story compile --layer scene-cards --chapter %s --force", chapterID)
	}
}

func sceneCardRecoveryHint(action string) string {
	switch action {
	case "fallback":
		return "fallback card, regeneration recommended"
	case "compact-retry":
		return "compact retry, review recommended"
	case "retry":
		return "validated after retry, review optional"
	default:
		return action + ", review recommended"
	}
}

func uniqueRecoveryChapters(events []legacyanalysis.SceneCardRecoveryEvent) []string {
	seen := make(map[string]bool, len(events))
	for _, event := range events {
		if strings.TrimSpace(event.ChapterID) == "" {
			continue
		}
		seen[event.ChapterID] = true
	}
	chapters := make([]string, 0, len(seen))
	for chapterID := range seen {
		chapters = append(chapters, chapterID)
	}
	sort.Strings(chapters)
	return chapters
}

func newCompilePrincipalsCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "principals",
		Short: "Prepare host-agent role-analysis work",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAgentCompile("role-analysis", "", "", false, false, "", force)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "recompute character role assessments")
	return cmd
}

// newCompileStatusCmd shows the current compilation status.
func newCompileStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show legacy analysis artifact counts",
		Long:  "Show legacy model artifact counts. Use story analysis list for current candidates and story tasks status <run-id> for host-agent run state.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := openProject()
			if err != nil {
				return err
			}
			st, err := openIndex(p)
			if err != nil {
				return err
			}
			defer st.Close()
			chapters, paragraphs, err := st.Counts()
			if err != nil {
				return err
			}
			scenes, cards, err := st.SceneCounts()
			if err != nil {
				return err
			}
			entities, occurrences, err := st.EntityCounts()
			if err != nil {
				return err
			}
			summaries, chapterSummaries, bookSummaries, err := st.SummaryCounts()
			if err != nil {
				return err
			}
			recoveryEvents, err := indexedSceneCardRecoveryEvents(st)
			if err != nil {
				return err
			}
			fallbacks := sceneCardRecoveryActionCount(recoveryEvents, "fallback")
			sceneHints, err := indexedSingleSceneChapterHints(st)
			if err != nil {
				return err
			}
			roles, principalRoles, err := indexedCharacterRoleCounts(p)
			if err != nil {
				return err
			}
			identities, _, err := legacyanalysis.ReadEffectiveCharacterIdentities(p)
			if err != nil {
				return err
			}
			if flags.jsonOut {
				return printJSON(map[string]any{
					"chapters":                         chapters,
					"paragraphs":                       paragraphs,
					"scenes":                           scenes,
					"scene_cards":                      cards,
					"single_scene_chapter_suggestions": sceneHints,
					"scene_card_recoveries":            len(recoveryEvents),
					"scene_card_fallbacks":             fallbacks,
					"scene_card_recovery_events":       recoveryEvents,
					"entities":                         entities,
					"character_identities":             len(identities),

					"occurrences":          occurrences,
					"summaries":            summaries,
					"chapter_summaries":    chapterSummaries,
					"book_summaries":       bookSummaries,
					"character_roles":      roles,
					"principal_characters": principalRoles,
				})
			}
			info("Legacy analysis artifacts (current candidates: story analysis list; runs: story tasks status <run-id>)")
			info("Chapters:              %d", chapters)
			info("Paragraphs:            %d", paragraphs)
			info("Scenes:                %d", scenes)
			info("Scene split suggestions: %d", len(sceneHints))
			printSingleSceneChapterHints(sceneHints)
			info("Scene cards:           %d", cards)
			info("Scene card recoveries: %d", len(recoveryEvents))
			info("Scene card fallbacks:  %d", fallbacks)
			printSceneCardRecoveryHints(recoveryEvents)
			info("Entities:              %d", entities)
			info("Character identities:  %d", len(identities))
			info("Occurrences:           %d", occurrences)
			info("Summaries:             %d", summaries)
			info("Chapter summaries:     %d", chapterSummaries)
			info("Book summaries:        %d", bookSummaries)
			info("Character roles:       %d", roles)
			info("Principal characters:  %d", principalRoles)
			return nil
		},
	}
}

func indexedCharacterRoleCounts(p *project.Project) (roles, principals int, err error) {
	records, _, err := legacyanalysis.ReadLatestCharacterRoles(p.Path(filepath.Join(project.ModelDir, "character_roles.jsonl")))
	if err != nil {
		return 0, 0, err
	}
	for _, record := range records {
		roles++
		if record.Classification == legacyanalysis.CharacterClassificationPrincipal {
			principals++
		}
	}
	return roles, principals, nil
}
