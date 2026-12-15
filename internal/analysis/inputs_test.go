package analysis

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/syncmanuscript"
)

func inputProject(t *testing.T) (*project.Project, []*manuscript.Chapter) {
	t.Helper()
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{Title: "Task inputs"})
	if err != nil {
		t.Fatal(err)
	}
	chapters := []*manuscript.Chapter{
		{ID: "ch-0001", Order: 1, Title: "One", File: "chapters/ch-0001.md", SourceKey: "one.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, ParagraphID: "p-1", Text: "Mara starts."}, {Type: manuscript.BlockHeading, Text: "## Later"}, {Type: manuscript.BlockSceneBreak, Text: "***"}, {Type: manuscript.BlockParagraph, ParagraphID: "p-2", Text: "Mara returns."}}},
		{ID: "ch-0002", Order: 2, Title: "Two", File: "chapters/ch-0002.md", SourceKey: "two.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, ParagraphID: "p-3", Text: "Elias waits."}}},
	}
	toc := manuscript.TOC{Version: 1}
	for _, ch := range chapters {
		if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), ch); err != nil {
			t.Fatal(err)
		}
		toc.Chapters = append(toc.Chapters, manuscript.TOCEntry{ID: ch.ID, Order: ch.Order, Title: ch.Title, File: ch.File, SourceKey: ch.SourceKey})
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

func loadInputSnapshot(t *testing.T, p *project.Project) *inputSnapshot {
	t.Helper()
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	s, err := readInputs(p, repo)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func localInputWork() Work {
	return Work{Kind: "scene-analysis", ChapterID: "ch-0001", LogicalKey: "scene-analysis:ch-0001"}
}
func bookInputWork() Work { return Work{Kind: "book-summary", LogicalKey: "book-summary:book"} }

func TestScopedInputsIgnoreUnrelatedEditAndUnrelatedSyncOccurrences(t *testing.T) {
	p, chapters := inputProject(t)
	before := loadInputSnapshot(t, p)
	signature, refs, synced, err := before.workInputs(localInputWork())
	if err != nil || !synced || len(refs) != 2 {
		t.Fatalf("baseline inputs: %s %v %v %v", signature, refs, synced, err)
	}
	chapters[1].Blocks[0].Text = "Elias leaves."
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapters[1]); err != nil {
		t.Fatal(err)
	}
	edited := loadInputSnapshot(t, p)
	unchanged, _, synced, err := edited.workInputs(localInputWork())
	if err != nil || !synced || unchanged != signature {
		t.Fatalf("unrelated edit staled local task: %s %v %v", unchanged, synced, err)
	}
	if _, _, synced, err := edited.workInputs(bookInputWork()); err != nil || synced {
		t.Fatalf("book ignored unrelated local edit: %v %v", synced, err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.CommitSync(manuscriptrepo.SyncInput{Signature: "unrelated-chapter-edit", MatchingPolicyVersion: "test", Chapters: chapters})
	repo.Close()
	if err != nil {
		t.Fatal(err)
	}
	after := loadInputSnapshot(t, p)
	unchanged, newRefs, synced, err := after.workInputs(localInputWork())
	if err != nil || !synced || unchanged != signature {
		t.Fatalf("unrelated sync staled local task: %s %v %v", unchanged, synced, err)
	}
	if refs[0].SourceRevisionID == newRefs[0].SourceRevisionID || refs[0].ParagraphRevisionID != newRefs[0].ParagraphRevisionID {
		t.Fatal("fixture did not recreate source occurrences while preserving paragraph revisions")
	}
	if !reflect.DeepEqual(after.ChapterIDs, []string{"ch-0001", "ch-0002"}) {
		t.Fatalf("durable chapter order: %v", after.ChapterIDs)
	}
}

func TestScopedInputsNeverReadUnrelatedMissingChapter(t *testing.T) {
	p, chapters := inputProject(t)
	before := loadInputSnapshot(t, p)
	want, _, _, err := before.workInputs(localInputWork())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p.Path(filepath.Join(project.ManuscriptDir, chapters[1].File))); err != nil {
		t.Fatal(err)
	}
	after := loadInputSnapshot(t, p)
	got, _, synced, err := after.workInputs(localInputWork())
	if err != nil || !synced || got != want {
		t.Fatalf("unrelated missing chapter staled local task: %v %v", synced, err)
	}
	if _, _, _, err := after.workInputs(bookInputWork()); !errors.Is(err, ErrStaleInputs) {
		t.Fatalf("book did not reject missing selected file: %v", err)
	}
}

func TestSelectedSourceAndTOCChangesAreUnsynchronized(t *testing.T) {
	for _, change := range []string{"paragraph", "heading", "title", "toc-title", "toc-order", "toc-source-key", "toc-file", "legacy-marker"} {
		t.Run(change, func(t *testing.T) {
			p, _ := inputProject(t)
			before := loadInputSnapshot(t, p)
			want, _, _, err := before.workInputs(localInputWork())
			if err != nil {
				t.Fatal(err)
			}
			chapterPath := p.Path("manuscript/chapters/ch-0001.md")
			data, err := os.ReadFile(chapterPath)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "paragraph":
				data = []byte(strings.Replace(string(data), "Mara starts.", "Mara stopped.", 1))
			case "heading":
				data = []byte(strings.Replace(string(data), "## Later", "## Earlier", 1))
			case "title":
				data = []byte(strings.Replace(string(data), "# One", "# Changed", 1))
			case "legacy-marker":
				data = []byte(strings.Replace(string(data), "Mara starts.", "<!-- story:paragraph id=\"p-01ARZ3NDEKTSV4RRFFQ69G5FAV\" -->\nMara starts.", 1))
			default:
				toc, err := manuscript.LoadTOC(p.Path(project.TOCPath))
				if err != nil {
					t.Fatal(err)
				}
				switch change {
				case "toc-title":
					toc.Chapters[0].Title = "Changed"
				case "toc-order":
					toc.Chapters[0].Order = 9
				case "toc-source-key":
					toc.Chapters[0].SourceKey = "replacement.md"
				case "toc-file":
					toc.Chapters[0].File = "chapters/replacement.md"
					if err := os.WriteFile(p.Path("manuscript/chapters/replacement.md"), data, 0600); err != nil {
						t.Fatal(err)
					}
				}
				if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(chapterPath, data, 0600); err != nil {
				t.Fatal(err)
			}
			after := loadInputSnapshot(t, p)
			got, _, synced, err := after.workInputs(localInputWork())
			if err != nil || synced || got == want {
				t.Fatalf("selected %s change ignored: signature=%s synced=%v err=%v", change, got, synced, err)
			}
		})
	}
}

func TestBookInputsBindFullTOCMembershipAndOrder(t *testing.T) {
	for _, change := range []string{"append", "delete", "reorder"} {
		t.Run(change, func(t *testing.T) {
			p, _ := inputProject(t)
			before := loadInputSnapshot(t, p)
			want, _, _, err := before.workInputs(bookInputWork())
			if err != nil {
				t.Fatal(err)
			}
			toc, err := manuscript.LoadTOC(p.Path(project.TOCPath))
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "append":
				toc.Chapters = append(toc.Chapters, manuscript.TOCEntry{ID: "ch-0003", Order: 3, Title: "Three", File: "chapters/ch-0003.md"})
			case "delete":
				toc.Chapters = toc.Chapters[:1]
			case "reorder":
				toc.Chapters[0], toc.Chapters[1] = toc.Chapters[1], toc.Chapters[0]
			}
			if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
				t.Fatal(err)
			}
			after := loadInputSnapshot(t, p)
			got, _, synced, err := after.workInputs(bookInputWork())
			if err != nil || synced || got == want {
				t.Fatalf("book %s ignored: %s %v %v", change, got, synced, err)
			}
			localGot, _, localSynced, err := after.workInputs(localInputWork())
			localWant, _, _, _ := before.workInputs(localInputWork())
			if err != nil || !localSynced || localGot != localWant {
				t.Fatalf("unrelated TOC %s staled selected chapter: %v %v", change, localSynced, err)
			}
		})
	}
}

func TestInputsRejectUnsafeAndMissingSelectedPaths(t *testing.T) {
	for _, rel := range []string{"../outside.md", "chapters/../../outside.md", "C:/outside.md", "C:\\outside.md", "/outside.md", "\\\\server\\share\\outside.md", "", "chapters/missing.md"} {
		t.Run(rel, func(t *testing.T) {
			p, _ := inputProject(t)
			toc, err := manuscript.LoadTOC(p.Path(project.TOCPath))
			if err != nil {
				t.Fatal(err)
			}
			toc.Chapters[0].File = rel
			// Bypass the writer's path guard to model an untrusted persisted TOC.
			var raw strings.Builder
			if err := toml.NewEncoder(&raw).Encode(toc); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p.Path(project.TOCPath), []byte(raw.String()), 0600); err != nil {
				t.Fatal(err)
			}
			s := loadInputSnapshot(t, p)
			if _, _, _, err := s.workInputs(localInputWork()); !errors.Is(err, ErrStaleInputs) {
				t.Fatalf("unsafe/missing path accepted: %v", err)
			}
		})
	}
}

func TestInputsRejectSymlinkComponents(t *testing.T) {
	p, _ := inputProject(t)
	outside := t.TempDir()
	target := filepath.Join(outside, "chapter.md")
	if err := os.WriteFile(target, []byte("# One\n\nOutside.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	link := p.Path("manuscript/linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	toc, err := manuscript.LoadTOC(p.Path(project.TOCPath))
	if err != nil {
		t.Fatal(err)
	}
	toc.Chapters[0].File = "linked/chapter.md"
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
		t.Fatal(err)
	}
	s := loadInputSnapshot(t, p)
	if _, _, _, err := s.workInputs(localInputWork()); !errors.Is(err, ErrStaleInputs) {
		t.Fatalf("symlink component accepted: %v", err)
	}
}

func TestSelectedDuplicateTOCEntryIsNotSilentlyChosen(t *testing.T) {
	p, _ := inputProject(t)
	toc, err := manuscript.LoadTOC(p.Path(project.TOCPath))
	if err != nil {
		t.Fatal(err)
	}
	toc.Chapters = append(toc.Chapters, toc.Chapters[0])
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
		t.Fatal(err)
	}
	s := loadInputSnapshot(t, p)
	if _, _, _, err := s.workInputs(localInputWork()); !errors.Is(err, ErrStaleInputs) {
		t.Fatalf("duplicate selected entry accepted: %v", err)
	}
}

func TestInputSignaturesArePortableAndIncludeParserConfiguration(t *testing.T) {
	p, _ := inputProject(t)
	before := loadInputSnapshot(t, p)
	local, _, _, err := before.workInputs(localInputWork())
	if err != nil {
		t.Fatal(err)
	}
	book, _, _, err := before.workInputs(bookInputWork())
	if err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(filepath.Dir(p.Dir), "moved")
	if err := os.Rename(p.Dir, moved); err != nil {
		t.Fatal(err)
	}
	p.Dir = moved
	after := loadInputSnapshot(t, p)
	got, _, synced, err := after.workInputs(localInputWork())
	if err != nil || !synced || got != local {
		t.Fatalf("relocation staled local signature: %v %v", synced, err)
	}
	got, _, synced, err = after.workInputs(bookInputWork())
	if err != nil || !synced || got != book {
		t.Fatalf("relocation staled book signature: %v %v", synced, err)
	}
	p.Config.Manuscript.SceneBreakMarkers = append(p.Config.Manuscript.SceneBreakMarkers, "~~~")
	configured := loadInputSnapshot(t, p)
	got, _, synced, err = configured.workInputs(localInputWork())
	if err != nil || !synced || got == local {
		t.Fatalf("parser configuration missing from signature: %v %v", synced, err)
	}
}

func TestEmptyInitializedProjectNeedsNoTOCForInputInspection(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "empty"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s := loadInputSnapshot(t, p)
	if len(s.ChapterIDs) != 0 {
		t.Fatal("empty project acquired chapters")
	}
}

func TestInputParserAgreesWithSyncForAdjacentHeadingAndProse(t *testing.T) {
	p, _ := inputProject(t)
	raw := "# One\n\nMara starts.\n\n## Heading\nProse follows without a blank line.\n\nMara returns.\n"
	if err := os.WriteFile(p.Path("manuscript/chapters/ch-0001.md"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := syncmanuscript.BuildPlan(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := syncmanuscript.Commit(p, plan); err != nil {
		t.Fatal(err)
	}
	s := loadInputSnapshot(t, p)
	if _, _, synced, err := s.workInputs(localInputWork()); err != nil || !synced {
		t.Fatalf("task parser disagrees with synchronized Markdown: %v %v", synced, err)
	}
}
