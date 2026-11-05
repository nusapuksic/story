package portable

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
)

func TestPortablePreservesRevertedSyncSnapshotAndGuardsItsFormat(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "source"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	var latest manuscriptrepo.SyncResult
	for _, text := range []string{"A", "B", "A"} {
		chapter := &manuscript.Chapter{ID: "ch-0001", Order: 1, Title: "Chapter", File: "chapters/ch-0001.md", SourceKey: "chapter.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, ParagraphID: "p-one", Text: text}}}
		if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapter); err != nil {
			t.Fatal(err)
		}
		if err := manuscript.SaveTOC(p.Path(project.TOCPath), manuscript.TOC{Version: 1, Chapters: []manuscript.TOCEntry{{ID: chapter.ID, Order: chapter.Order, Title: chapter.Title, File: chapter.File, SourceKey: chapter.SourceKey}}}); err != nil {
			t.Fatal(err)
		}
		latest, err = repo.CommitSync(manuscriptrepo.SyncInput{Signature: text, MatchingPolicyVersion: "test", Chapters: []*manuscript.Chapter{chapter}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(t.TempDir(), "export")
	manifest, err := Export(p, directory)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Counts["sync_runs"] != 3 {
		t.Fatalf("lost sync history: %#v", manifest.Counts)
	}
	restored, err := Restore(directory, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	repo, err = manuscriptrepo.Open(restored.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	if signature, err := repo.CurrentSignature(); err != nil || signature != "A" {
		t.Fatalf("restored current signature: %q %v", signature, err)
	}
	chapters, err := repo.CurrentChapters()
	if err != nil || len(chapters) != 1 || chapters[0].Blocks[0].Text != "A" || chapters[0].Blocks[0].ParagraphID != "p-one" {
		t.Fatalf("restored reversion: %#v %v", chapters, err)
	}
	if retry, err := repo.CommitSync(manuscriptrepo.SyncInput{Signature: "A", MatchingPolicyVersion: "test", Chapters: chapters}); err != nil || retry.Committed || retry.RunID != latest.RunID {
		t.Fatalf("restored retry: %#v %v", retry, err)
	}
	repo.Close()
	manifest.Format = LegacyFormatVersion
	if err := writeManifest(directory, manifest); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(directory); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("v1 relabeled transition: %v", err)
	}
	manifest.Format = FormatVersion
	path := filepath.Join(directory, filepath.FromSlash(durableJSONLPath))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var changed bytes.Buffer
	encoder := json.NewEncoder(&changed)
	for {
		var record durableRecord
		if err := decoder.Decode(&record); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if record.Table == "sync_runs" {
			delete(record.Row, "content_signature")
		}
		if err := encoder.Encode(record); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, changed.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest.Files[durableJSONLPath], err = fileHash(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeManifest(directory, manifest); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(directory); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("v2 missing sync content signature: %v", err)
	}
}
