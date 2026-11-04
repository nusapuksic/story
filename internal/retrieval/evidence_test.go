package retrieval_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/retrieval"
)

func evidenceProject(t *testing.T) (*project.Project, []*manuscript.Chapter) {
	t.Helper()
	p, err := project.Init(filepath.Join(t.TempDir(), "novel"), project.InitOptions{Title: "Evidence"})
	if err != nil {
		t.Fatal(err)
	}
	chapters := []*manuscript.Chapter{
		{ID: "ch-0001", Order: 1, Title: "One", File: "chapters/ch-0001.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, ParagraphID: "p-1", Text: "Mara knows the forest road."}, {Type: manuscript.BlockParagraph, ParagraphID: "p-2", Text: "Mara hides a letter."}}},
		{ID: "ch-0002", Order: 2, Title: "Two", File: "chapters/ch-0002.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, ParagraphID: "p-3", Text: "Mara returns alone."}}},
	}
	toc := manuscript.TOC{Version: 1}
	for _, ch := range chapters {
		if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), ch); err != nil {
			t.Fatal(err)
		}
		toc.Chapters = append(toc.Chapters, manuscript.TOCEntry{ID: ch.ID, Order: ch.Order, Title: ch.Title, File: ch.File})
	}
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	if err := repo.StoreBaseline(chapters); err != nil {
		t.Fatal(err)
	}
	return p, chapters
}

func addIntent(t *testing.T, p *project.Project, text string) authorcontext.Entry {
	t.Helper()
	entry, err := authorcontext.Apply(p.Dir, authorcontext.Proposal{Action: "create", Kind: "intent", Text: text}, authorcontext.Authorization{Actor: "author", Source: "explicit test authorization"})
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestEvidenceSeparatesConflictingAuthorIntentAndLegacyAnalysis(t *testing.T) {
	p, _ := evidenceProject(t)
	intent := addIntent(t, p, "Mara must never know the forest road.")
	legacy := `{"record_type":"chapter_summary","chapter_id":"ch-0001","summary":"Mara knows the forest road.","evidence":["p-1"]}` + "\n"
	if err := os.WriteFile(p.Path("model/summaries.jsonl"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := retrieval.Retrieve(p, "forest road", retrieval.EvidenceOptions{Basis: "both"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.ManuscriptEvidence) != 1 || len(r.AuthorContext) != 1 || len(r.Analysis) != 1 {
		t.Fatalf("collections: %+v", r.ReturnedCounts)
	}
	if r.AuthorContext[0].ID != intent.ID || r.AuthorContext[0].Trust != "author_declaration" || r.ManuscriptEvidence[0].Origin != "manuscript" {
		t.Fatalf("origins lost: %+v", r)
	}
	if r.Analysis[0].Freshness != "unknown_legacy_revision_binding" || len(r.MissingAnalysis) == 0 {
		t.Fatalf("legacy analysis falsely fresh: %+v", r)
	}
	if r.UnsynchronizedMarkdown {
		t.Fatal("unchanged fixture marked unsynchronized")
	}
	only, err := retrieval.Retrieve(p, "forest road", retrieval.EvidenceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(only.AuthorContext) != 0 {
		t.Fatal("default basis exposed author context")
	}
	authorOnly, err := retrieval.Retrieve(p, "forest road", retrieval.EvidenceOptions{Basis: "author-context"})
	if err != nil {
		t.Fatal(err)
	}
	if len(authorOnly.ManuscriptEvidence) != 0 || len(authorOnly.Analysis) != 0 || len(authorOnly.AuthorContext) != 1 {
		t.Fatalf("author basis mixed sources: %+v", authorOnly)
	}
	if authorOnly.AuthorContextScope != "project" || len(authorOnly.SearchedChapterScope) != 0 || len(authorOnly.MissingAnalysis) != 0 {
		t.Fatalf("author-only scope misleading: %+v", authorOnly)
	}
}

func TestEvidenceSignaturesAndCursorSurviveProjectRelocation(t *testing.T) {
	p, _ := evidenceProject(t)
	page, err := retrieval.Retrieve(p, "Mara", retrieval.EvidenceOptions{MaxRecords: 1})
	if err != nil {
		t.Fatal(err)
	}
	signature, err := retrieval.SourceSignature(p)
	if err != nil {
		t.Fatal(err)
	}
	if signature != page.SourceSignature {
		t.Fatal("task and evidence signatures disagree")
	}
	moved := filepath.Join(filepath.Dir(p.Dir), "moved")
	if err := os.Rename(p.Dir, moved); err != nil {
		t.Fatal(err)
	}
	p.Dir = moved
	second, err := retrieval.Retrieve(p, "Mara", retrieval.EvidenceOptions{Cursor: page.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if second.SourceSignature != page.SourceSignature || second.ManuscriptEvidence[0].ParagraphID != "p-2" {
		t.Fatal("relocation invalidated immutable evidence")
	}
}

func TestEvidenceTitleOnlyMarkdownEditIsUnsynchronized(t *testing.T) {
	p, _ := evidenceProject(t)
	path := p.Path("manuscript/chapters/ch-0001.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), "# One", "# Changed title", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := retrieval.Retrieve(p, "Mara", retrieval.EvidenceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !r.UnsynchronizedMarkdown {
		t.Fatal("title-only edit falsely synchronized")
	}
}

func TestEvidencePaginationScopeAndExactBudgetMetadata(t *testing.T) {
	p, _ := evidenceProject(t)
	first, err := retrieval.Retrieve(p, "Mara", retrieval.EvidenceOptions{MaxRecords: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !first.Limits.Truncated || first.Limits.TruncationReason != "record_limit" || first.NextCursor == "" || first.ManuscriptEvidence[0].ParagraphID != "p-1" {
		t.Fatalf("first page: %+v", first)
	}
	encoded, _ := json.Marshal(first.ManuscriptEvidence[0])
	if len(encoded) != first.Limits.ReturnedBytes || first.Limits.ReturnedRecords != 1 {
		t.Fatal("inaccurate byte/record accounting")
	}
	second, err := retrieval.Retrieve(p, "Mara", retrieval.EvidenceOptions{MaxRecords: 2, Cursor: first.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if second.Limits.Truncated || second.NextCursor != "" || len(second.ManuscriptEvidence) != 2 || second.ManuscriptEvidence[0].ParagraphID != "p-2" {
		t.Fatalf("exact final page: %+v", second)
	}
	scoped, err := retrieval.Retrieve(p, "Mara", retrieval.EvidenceOptions{ChapterID: "ch-0002", MaxRecords: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(scoped.SearchedChapterScope) != 1 || scoped.SearchedChapterScope[0] != "ch-0002" || len(scoped.ManuscriptEvidence) != 1 || scoped.Limits.Truncated {
		t.Fatalf("restricted scope: %+v", scoped)
	}
	empty, err := retrieval.Retrieve(p, "absent", retrieval.EvidenceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if empty.Limits.ReturnedRecords != 0 || empty.Limits.Truncated || len(empty.SearchedChapterScope) != 2 || !strings.Contains(empty.Coverage, "never establish") {
		t.Fatalf("empty metadata: %+v", empty)
	}
	if _, err := retrieval.Retrieve(p, "Mara", retrieval.EvidenceOptions{ChapterID: "missing"}); err == nil {
		t.Fatal("unknown scope silently searched")
	}
	if _, err := retrieval.Retrieve(p, "other", retrieval.EvidenceOptions{Cursor: first.NextCursor}); !errors.Is(err, retrieval.ErrInvalidCursor) {
		t.Fatalf("changed request cursor: %v", err)
	}
}

func TestEvidenceOversizedRecordCanBeRetriedWithLargerBudget(t *testing.T) {
	p, _ := evidenceProject(t)
	small, err := retrieval.Retrieve(p, "Mara", retrieval.EvidenceOptions{MaxBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !small.Limits.Truncated || small.Limits.TruncationReason != "oversized_record" || small.Limits.ReturnedBytes != 0 || small.NextCursor == "" {
		t.Fatalf("oversized metadata: %+v", small)
	}
	retry, err := retrieval.Retrieve(p, "Mara", retrieval.EvidenceOptions{Cursor: small.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if len(retry.ManuscriptEvidence) != 3 {
		t.Fatal("oversized record skipped")
	}
}

func TestEvidenceCursorRejectsEachChangedAuthority(t *testing.T) {
	for _, authority := range []string{"source", "context", "selection", "sync"} {
		t.Run(authority, func(t *testing.T) {
			p, chapters := evidenceProject(t)
			page, err := retrieval.Retrieve(p, "Mara", retrieval.EvidenceOptions{MaxRecords: 1})
			if err != nil {
				t.Fatal(err)
			}
			switch authority {
			case "source":
				if err := os.WriteFile(p.Path("manuscript/chapters/ch-0001.md"), []byte("# One\n\nMara changed.\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			case "context":
				addIntent(t, p, "Mara is intended to return.")
			case "selection":
				if err := os.WriteFile(p.Path("reviews/decisions.jsonl"), []byte("{}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			case "sync":
				repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
				if err != nil {
					t.Fatal(err)
				}
				_, err = repo.CommitSync(manuscriptrepo.SyncInput{Signature: "test-new-snapshot", MatchingPolicyVersion: "test", Chapters: chapters})
				repo.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			_, err = retrieval.Retrieve(p, "Mara", retrieval.EvidenceOptions{MaxRecords: 1, Cursor: page.NextCursor})
			if !errors.Is(err, retrieval.ErrStaleCursor) {
				t.Fatalf("changed %s accepted cursor: %v", authority, err)
			}
		})
	}
}

func TestEvidenceUnsynchronizedMarkdownKeepsHistoricalRevisionResolvable(t *testing.T) {
	p, chapters := evidenceProject(t)
	before, err := retrieval.Retrieve(p, "forest road", retrieval.EvidenceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ref := before.ManuscriptEvidence[0]
	chapters[0].Blocks[0].Text = "Mara forgot the forest road."
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapters[0]); err != nil {
		t.Fatal(err)
	}
	unsynced, err := retrieval.Retrieve(p, "forest road", retrieval.EvidenceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !unsynced.UnsynchronizedMarkdown || unsynced.ManuscriptEvidence[0].Text != ref.Text || unsynced.ManuscriptEvidence[0].Freshness != "stale_to_markdown" {
		t.Fatalf("unsynced evidence: %+v", unsynced)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	if _, err := repo.CommitSync(manuscriptrepo.SyncInput{Signature: "changed", MatchingPolicyVersion: "test", Chapters: chapters}); err != nil {
		t.Fatal(err)
	}
	// Regression: CurrentChapters must close its sync header query before
	// loading blocks on the repository's single SQLite connection.
	current, err := repo.CurrentChapters()
	if err != nil {
		t.Fatal(err)
	}
	if current[0].Blocks[0].Text != chapters[0].Blocks[0].Text {
		t.Fatal("current sync not read")
	}
	historical, err := repo.ResolveParagraphRevision(ref.ParagraphID, ref.ParagraphRevisionID, ref.SourceRevisionID)
	if err != nil {
		t.Fatal(err)
	}
	if historical.Text != ref.Text {
		t.Fatal("historical citation substituted current prose")
	}
	if _, err := repo.ResolveParagraphRevision(ref.ParagraphID, ref.ParagraphRevisionID, "missing-source"); !errors.Is(err, manuscriptrepo.ErrNotFound) {
		t.Fatalf("invalid occurrence resolved: %v", err)
	}
	after, err := retrieval.Retrieve(p, "forest road", retrieval.EvidenceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if after.UnsynchronizedMarkdown || after.ManuscriptEvidence[0].ParagraphRevisionID == ref.ParagraphRevisionID {
		t.Fatalf("new revision metadata: %+v", after)
	}
}
