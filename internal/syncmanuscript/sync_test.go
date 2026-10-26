package syncmanuscript

import (
	"path/filepath"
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
