package manuscriptrepo

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/manuscript"
)

func TestSyncReversionPublishesNewCurrentSnapshotAndPreservesHistory(t *testing.T) {
	repo, err := Initialize(filepath.Join(t.TempDir(), "story.sqlite"), ProjectMetadata{ProjectID: "project"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	refs := []ParagraphReference{}
	runs := []string{}
	for i, content := range []string{"A", "B", "A", "B", "A"} {
		chapter := &manuscript.Chapter{ID: "ch-0001", Order: 1, Title: "Chapter", File: "chapters/ch-0001.md", SourceKey: "chapter.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, ParagraphID: "p-one", Text: content}}}
		result, err := repo.CommitSync(SyncInput{Signature: content, MatchingPolicyVersion: "test", Chapters: []*manuscript.Chapter{chapter}})
		if err != nil || !result.Committed {
			t.Fatalf("transition %d to %s: %#v %v", i, content, result, err)
		}
		for _, earlier := range runs {
			if result.RunID == earlier {
				t.Fatal("reversion reused historical operation")
			}
		}
		runs = append(runs, result.RunID)
		current, err := repo.CurrentChapters()
		if err != nil || len(current) != 1 || current[0].Blocks[0].Text != content || current[0].Blocks[0].ParagraphID != "p-one" {
			t.Fatalf("current snapshot: %#v %v", current, err)
		}
		if signature, err := repo.CurrentSignature(); err != nil || signature != content {
			t.Fatalf("current content signature: %q %v", signature, err)
		}
		_, evidence, err := repo.EvidenceSnapshot()
		if err != nil || len(evidence) != 1 || evidence[0].Text != content || evidence[0].ParagraphID != "p-one" {
			t.Fatalf("evidence snapshot: %#v %v", evidence, err)
		}
		refs = append(refs, evidence[0])
		retry, err := repo.CommitSync(SyncInput{Signature: content, MatchingPolicyVersion: "test", Chapters: []*manuscript.Chapter{chapter}})
		if err != nil || retry.Committed || retry.RunID != result.RunID {
			t.Fatalf("current retry: %#v %v", retry, err)
		}
	}
	for i, ref := range refs {
		resolved, err := repo.ResolveParagraphRevision(ref.ParagraphID, ref.ParagraphRevisionID, ref.SourceRevisionID)
		if err != nil || resolved.Text != []string{"A", "B", "A", "B", "A"}[i] {
			t.Fatalf("historical reference %d: %#v %v", i, resolved, err)
		}
	}
	var count int
	if err := repo.db.QueryRow(`SELECT COUNT(*) FROM sync_runs`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 5 {
		t.Fatalf("retry created extra runs: %d", count)
	}
}

func TestMigrationBackfillsHistoricalSyncContentSignature(t *testing.T) {
	path := filepath.Join(t.TempDir(), "story.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations {
		if migration.version >= 6 {
			break
		}
		if _, err := db.Exec(migration.up); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (?, 'now')`, migration.version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO sync_runs(id,input_signature,matching_policy_version,status,summary_json,created_at,committed_at) VALUES ('old-run','old-content','test','committed','{}','2026-11-04T12:00:00Z','2026-11-04T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	repo, err := Upgrade(path)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	if signature, err := repo.CurrentSignature(); err != nil || signature != "old-content" {
		t.Fatalf("backfill current signature: %q %v", signature, err)
	}
	var content string
	if err := repo.db.QueryRow(`SELECT content_signature FROM sync_runs WHERE id='old-run'`).Scan(&content); err != nil || content != "old-content" {
		t.Fatalf("backfill: %q %v", content, err)
	}
}

func TestSyncReusesLatestParagraphRevisionAcrossVariableTimestampPrecision(t *testing.T) {
	repo, err := Initialize(filepath.Join(t.TempDir(), "story.sqlite"), ProjectMetadata{ProjectID: "project"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	chapter := &manuscript.Chapter{ID: "ch-0001", Order: 1, Title: "Chapter", File: "chapters/ch-0001.md", SourceKey: "chapter.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, ParagraphID: "p-one", Text: "A"}}}
	refs := []ParagraphReference{}
	for _, text := range []string{"A", "B"} {
		chapter.Blocks[0].Text = text
		if _, err := repo.CommitSync(SyncInput{Signature: text, MatchingPolicyVersion: "test", Chapters: []*manuscript.Chapter{chapter}}); err != nil {
			t.Fatal(err)
		}
		_, evidence, err := repo.EvidenceSnapshot()
		if err != nil || len(evidence) != 1 {
			t.Fatalf("evidence: %#v %v", evidence, err)
		}
		refs = append(refs, evidence[0])
	}
	for index, timestamp := range []string{"2026-11-04T12:00:00.1Z", "2026-11-04T12:00:00.11Z"} {
		if _, err := repo.db.Exec(`UPDATE paragraph_revisions SET created_at = ? WHERE id = ?`, timestamp, refs[index].ParagraphRevisionID); err != nil {
			t.Fatal(err)
		}
	}
	other := &manuscript.Chapter{ID: "ch-0002", Order: 2, Title: "Other", File: "chapters/ch-0002.md", SourceKey: "other.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, ParagraphID: "p-two", Text: "Other chapter."}}}
	if _, err := repo.CommitSync(SyncInput{Signature: "unrelated-chapter-added", MatchingPolicyVersion: "test", Chapters: []*manuscript.Chapter{chapter, other}}); err != nil {
		t.Fatal(err)
	}
	_, evidence, err := repo.EvidenceSnapshot()
	if err != nil || len(evidence) != 2 || evidence[0].ParagraphRevisionID != refs[1].ParagraphRevisionID || evidence[0].Text != "B" {
		t.Fatalf("unrelated sync changed unchanged paragraph revision: %#v %v", evidence, err)
	}
	var revisions int
	if err := repo.db.QueryRow(`SELECT COUNT(*) FROM paragraph_revisions WHERE paragraph_id='p-one'`).Scan(&revisions); err != nil || revisions != 2 {
		t.Fatalf("unrelated sync minted revision: %d %v", revisions, err)
	}
}
