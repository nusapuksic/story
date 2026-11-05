package syncmanuscript

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
)

func TestBuildPlanAndCommitPreserveIdentityAcrossEdit(t *testing.T) {
	p, old := syncFixture(t, "One", "Two")
	writeChapter(t, p, "One revised", "Two")
	plan, err := BuildPlan(p)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary.Revised != 1 || plan.Summary.Preserved != 1 || len(plan.Conflicts) != 0 {
		t.Fatalf("unexpected plan: %#v", plan.Summary)
	}
	if _, err := Commit(p, plan); err != nil {
		t.Fatal(err)
	}
	chapters := current(t, p)
	if got := chapters[0].Blocks[0]; got.ParagraphID != old[0] || got.Text != "One revised" {
		t.Fatalf("edited block = %#v, want %q and revised text", got, old[0])
	}
	if got := chapters[0].Blocks[1].ParagraphID; got != old[1] {
		t.Fatalf("unchanged block ID = %q, want %q", got, old[1])
	}
}

func TestBuildPlanInsertionPreservesSurroundingIdentities(t *testing.T) {
	p, old := syncFixture(t, "One", "Three")
	writeChapter(t, p, "One", "Two", "Three")
	plan, err := BuildPlan(p)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary.Inserted != 1 || plan.Summary.Preserved != 2 || len(plan.Conflicts) != 0 {
		t.Fatalf("unexpected plan: %#v", plan.Summary)
	}
	if _, err := Commit(p, plan); err != nil {
		t.Fatal(err)
	}
	chapters := current(t, p)
	blocks := chapters[0].Blocks
	if blocks[0].ParagraphID != old[0] || blocks[2].ParagraphID != old[1] || blocks[1].ParagraphID == "" || blocks[1].ParagraphID == old[0] || blocks[1].ParagraphID == old[1] {
		t.Fatalf("insert reconciliation assigned unexpected IDs: %#v", blocks)
	}
}

func TestBuildPlanRejectsAmbiguousReplacement(t *testing.T) {
	p, _ := syncFixture(t, "Repeated", "Repeated")
	writeChapter(t, p, "First replacement", "Second replacement")
	plan, err := BuildPlan(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Conflicts) != 1 || plan.Conflicts[0].Kind != "ambiguous_replacement" {
		t.Fatalf("conflicts = %#v", plan.Conflicts)
	}
	if _, err := Commit(p, plan); err == nil {
		t.Fatal("ambiguous plan unexpectedly committed")
	}
	chapters := current(t, p)
	if chapters[0].Blocks[0].Text != "Repeated" {
		t.Fatalf("conflicted sync changed durable snapshot: %#v", chapters[0].Blocks)
	}
}

func TestNoOpPlanDoesNotWriteSnapshot(t *testing.T) {
	p, _ := syncFixture(t, "One")
	plan, err := BuildPlan(p)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Summary.Unchanged {
		t.Fatalf("no-op plan = %#v", plan.Summary)
	}
	result, err := Commit(p, plan)
	if err != nil {
		t.Fatal(err)
	}
	if result.Committed || result.RunID != "" {
		t.Fatalf("no-op result = %#v", result)
	}
}

func TestSyncCommitsNoncitableChangesWithoutRevisingParagraphs(t *testing.T) {
	p, ids := syncFixture(t, "One")
	path := p.Path("manuscript/chapters/ch-0001.md")
	for _, text := range []string{
		"# Chapter\n\n## Later\n\nOne\n\n***\n",
		"# Chapter\n\n## Earlier\n\nOne\n\n§\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		plan, err := BuildPlan(p)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Summary.Unchanged || plan.Summary.Revised != 0 || plan.Summary.Inserted != 0 || plan.Summary.Deleted != 0 || len(plan.Conflicts) != 0 {
			t.Fatalf("noncitable change ignored: %+v", plan)
		}
		result, err := Commit(p, plan)
		if err != nil || !result.Committed {
			t.Fatalf("noncitable sync: %+v %v", result, err)
		}
		ch := current(t, p)[0]
		if ch.Blocks[1].ParagraphID != ids[0] || ch.Blocks[0].Type != manuscript.BlockHeading || ch.Blocks[2].Type != manuscript.BlockSceneBreak {
			t.Fatalf("structure/identity lost: %+v", ch.Blocks)
		}
		again, err := BuildPlan(p)
		if err != nil || !again.Summary.Unchanged {
			t.Fatalf("committed structure remains stale: %+v %v", again, err)
		}
	}
}

func TestSyncCommitsTOCMetadataWithoutParagraphChanges(t *testing.T) {
	p, ids := syncFixture(t, "One")
	toc, err := manuscript.LoadTOC(p.Path(project.TOCPath))
	if err != nil {
		t.Fatal(err)
	}
	toc.Chapters[0].Order = 2
	toc.Chapters[0].SourceKey = "renamed-source.md"
	toc.Chapters[0].File = "chapters/renamed.md"
	data, err := os.ReadFile(p.Path("manuscript/chapters/ch-0001.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Path("manuscript/chapters/renamed.md"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
		t.Fatal(err)
	}
	plan, err := BuildPlan(p)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary.Unchanged || plan.Summary.Revised != 0 || len(plan.Conflicts) != 0 {
		t.Fatalf("TOC metadata ignored: %+v", plan)
	}
	if result, err := Commit(p, plan); err != nil || !result.Committed {
		t.Fatalf("TOC metadata sync: %+v %v", result, err)
	}
	ch := current(t, p)[0]
	if ch.Order != 2 || ch.SourceKey != "renamed-source.md" || ch.File != "chapters/renamed.md" || ch.Blocks[0].ParagraphID != ids[0] {
		t.Fatalf("TOC metadata/paragraph identity: %+v", ch)
	}
	if again, err := BuildPlan(p); err != nil || !again.Summary.Unchanged {
		t.Fatalf("metadata sync not a subsequent no-op: %+v %v", again, err)
	}
}

func TestSyncTitleConflictRequiresExplicitTOCAlignment(t *testing.T) {
	p, ids := syncFixture(t, "One")
	chapterPath := p.Path("manuscript/chapters/ch-0001.md")
	if err := os.WriteFile(chapterPath, []byte("# Changed title\n\nOne\n"), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := BuildPlan(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Conflicts) != 1 || plan.Conflicts[0].Kind != "chapter_title_conflict" || !strings.Contains(plan.Conflicts[0].Message, "align both titles") {
		t.Fatalf("title disagreement silently resolved: %+v", plan)
	}
	if _, err := Commit(p, plan); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting title committed: %v", err)
	}
	if ch := current(t, p)[0]; ch.Title != "Chapter" || ch.Blocks[0].ParagraphID != ids[0] {
		t.Fatalf("title conflict changed durable state: %+v", ch)
	}
	toc, err := manuscript.LoadTOC(p.Path(project.TOCPath))
	if err != nil {
		t.Fatal(err)
	}
	toc.Chapters[0].Title = "Changed title"
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
		t.Fatal(err)
	}
	aligned, err := BuildPlan(p)
	if err != nil || len(aligned.Conflicts) != 0 || aligned.Summary.Unchanged {
		t.Fatalf("aligned title not reconciled: %+v %v", aligned, err)
	}
	if result, err := Commit(p, aligned); err != nil || !result.Committed {
		t.Fatalf("aligned title commit: %+v %v", result, err)
	}
	if ch := current(t, p)[0]; ch.Title != "Changed title" || ch.Blocks[0].ParagraphID != ids[0] {
		t.Fatalf("aligned title/identity not preserved: %+v", ch)
	}
}

func TestSyncParagraphMovesCommitWithOriginalIdentities(t *testing.T) {
	p, ids := syncFixture(t, "One", "Two", "Three")
	writeChapter(t, p, "Three", "One", "Two")
	plan, err := BuildPlan(p)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary.Unchanged || plan.Summary.Revised != 0 || plan.Summary.Preserved != 3 || len(plan.Conflicts) != 0 {
		t.Fatalf("move ignored or reidentified: %+v", plan)
	}
	if result, err := Commit(p, plan); err != nil || !result.Committed {
		t.Fatalf("paragraph move commit: %+v %v", result, err)
	}
	blocks := current(t, p)[0].Blocks
	if blocks[0].ParagraphID != ids[2] || blocks[1].ParagraphID != ids[0] || blocks[2].ParagraphID != ids[1] {
		t.Fatalf("paragraph move identities changed: %+v", blocks)
	}
}

func TestSyncRejectsTOCSequenceThatDisagreesWithOrderValues(t *testing.T) {
	p, _ := syncFixture(t, "One")
	ch := &manuscript.Chapter{ID: "ch-0002", Order: 2, Title: "Second", File: "chapters/ch-0002.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, Text: "Second paragraph."}}}
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), ch); err != nil {
		t.Fatal(err)
	}
	toc, err := manuscript.LoadTOC(p.Path(project.TOCPath))
	if err != nil {
		t.Fatal(err)
	}
	toc.Chapters = append([]manuscript.TOCEntry{{ID: ch.ID, Order: ch.Order, Title: ch.Title, File: ch.File}}, toc.Chapters...)
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
		t.Fatal(err)
	}
	plan, err := BuildPlan(p)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, conflict := range plan.Conflicts {
		if conflict.Kind == "toc_order_conflict" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ambiguous chapter order ignored: %+v", plan)
	}
	if _, err := Commit(p, plan); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting chapter order committed: %v", err)
	}
}

func TestSyncRevertingToPreviouslySynchronizedProsePublishesCurrentSnapshot(t *testing.T) {
	p, ids := syncFixture(t, "Original paragraph.")
	runs := map[string]bool{}
	for _, text := range []string{"Changed to A.", "Changed to B.", "Changed to A."} {
		writeChapter(t, p, text)
		plan, err := BuildPlan(p)
		if err != nil || len(plan.Conflicts) != 0 || plan.Summary.Unchanged {
			t.Fatalf("reversion plan: %#v %v", plan, err)
		}
		result, err := Commit(p, plan)
		if err != nil || !result.Committed || runs[result.RunID] {
			t.Fatalf("reversion commit: %#v %v", result, err)
		}
		runs[result.RunID] = true
		chapters := current(t, p)
		if chapters[0].Blocks[0].Text != text || chapters[0].Blocks[0].ParagraphID != ids[0] {
			t.Fatalf("reversion current prose/identity: %#v", chapters[0].Blocks[0])
		}
	}
	plan, err := BuildPlan(p)
	if err != nil || !plan.Summary.Unchanged {
		t.Fatalf("current snapshot retry is not unchanged: %#v %v", plan, err)
	}
}

func syncFixture(t *testing.T, paragraphs ...string) (*project.Project, []string) {
	t.Helper()
	p, err := project.Init(t.TempDir(), project.InitOptions{Title: "sync"})
	if err != nil {
		t.Fatal(err)
	}
	blocks := make([]manuscript.Block, 0, len(paragraphs))
	ids := make([]string, 0, len(paragraphs))
	for i, text := range paragraphs {
		id := "p-fixture-" + string(rune('a'+i))
		ids = append(ids, id)
		blocks = append(blocks, manuscript.Block{Type: manuscript.BlockParagraph, ParagraphID: id, Text: text})
	}
	chapter := &manuscript.Chapter{ID: "ch-0001", Order: 1, Title: "Chapter", File: "chapters/ch-0001.md", SourceKey: "fixture.md", Blocks: blocks}
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapter); err != nil {
		t.Fatal(err)
	}
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), manuscript.TOC{Version: 1, Chapters: []manuscript.TOCEntry{{ID: chapter.ID, Order: chapter.Order, Title: chapter.Title, File: chapter.File, SourceKey: chapter.SourceKey}}}); err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.StoreBaseline([]*manuscript.Chapter{chapter}); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	return p, ids
}

func writeChapter(t *testing.T, p *project.Project, paragraphs ...string) {
	t.Helper()
	blocks := make([]manuscript.Block, 0, len(paragraphs))
	for _, text := range paragraphs {
		blocks = append(blocks, manuscript.Block{Type: manuscript.BlockParagraph, Text: text})
	}
	ch := &manuscript.Chapter{ID: "ch-0001", Order: 1, Title: "Chapter", File: "chapters/ch-0001.md", SourceKey: "fixture.md", Blocks: blocks}
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), ch); err != nil {
		t.Fatal(err)
	}
}

func current(t *testing.T, p *project.Project) []*manuscript.Chapter {
	t.Helper()
	repo, err := manuscriptrepo.Open(filepath.Join(p.Dir, project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	chapters, err := repo.CurrentChapters()
	if err != nil {
		t.Fatal(err)
	}
	return chapters
}
