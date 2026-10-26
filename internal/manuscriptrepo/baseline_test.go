package manuscriptrepo

import (
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/manuscript"
)

func TestStoreBaselineRoundTripsCurrentChapters(t *testing.T) {
	repo, err := Initialize(filepath.Join(t.TempDir(), "story.sqlite"), ProjectMetadata{ProjectID: "project-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	chapters := []*manuscript.Chapter{{ID: "ch-0001", Order: 1, Title: "One", File: "chapters/ch-0001.md", SourceKey: "one.md", Blocks: []manuscript.Block{
		{Type: manuscript.BlockParagraph, ParagraphID: "p-1", Text: "First paragraph.", LineStart: 3, LineEnd: 3},
		{Type: manuscript.BlockSceneBreak, Text: "***", LineStart: 5, LineEnd: 5},
		{Type: manuscript.BlockBlockquote, ParagraphID: "p-2", Text: "> Quoted.", LineStart: 7, LineEnd: 7},
	}}}
	if err := repo.StoreBaseline(chapters); err != nil {
		t.Fatal(err)
	}
	got, err := repo.CurrentChapters()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "ch-0001" || len(got[0].Blocks) != 3 {
		t.Fatalf("CurrentChapters = %#v", got)
	}
	if got[0].Blocks[0].ParagraphID != "p-1" || got[0].Blocks[2].ParagraphID != "p-2" {
		t.Fatalf("paragraph IDs not preserved: %#v", got[0].Blocks)
	}
	if got[0].Blocks[1].Type != manuscript.BlockSceneBreak || got[0].Blocks[1].Text != "***" {
		t.Fatalf("structural block lost: %#v", got[0].Blocks[1])
	}
	if err := repo.StoreBaseline(chapters); err == nil {
		t.Fatal("second baseline unexpectedly replaced durable history")
	}
}

func TestStoreBaselineRejectsMissingCitableIDWithoutWrites(t *testing.T) {
	repo, err := Initialize(filepath.Join(t.TempDir(), "story.sqlite"), ProjectMetadata{ProjectID: "project-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	err = repo.StoreBaseline([]*manuscript.Chapter{{ID: "ch-0001", Order: 1, Title: "One", File: "chapters/ch-0001.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, Text: "No ID"}}}})
	if err == nil {
		t.Fatal("missing paragraph ID unexpectedly accepted")
	}
	chapters, err := repo.CurrentChapters()
	if err != nil {
		t.Fatal(err)
	}
	if len(chapters) != 0 {
		t.Fatalf("failed baseline wrote chapters: %#v", chapters)
	}
}
