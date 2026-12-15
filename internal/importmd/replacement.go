package importmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/recovery"
	"github.com/nusapuksic/story/internal/syncmanuscript"
)

// replaceV2 publishes source replacement through a durable journal. The
// canonical filesystem is installed before the matching result is committed;
// any interruption before the database commit is explicitly recoverable.
func replaceV2(p *project.Project, runID string, prep *preparedImport, dryRun bool) (*syncmanuscript.Plan, error) {
	plan, err := syncmanuscript.BuildPlanForChapters(p, prep.Chapters)
	if err != nil {
		return nil, err
	}
	if len(plan.Conflicts) != 0 {
		return plan, fmt.Errorf("replacement import: %w", syncmanuscript.ErrConflict)
	}
	if dryRun {
		return plan, nil
	}
	recordRoot := filepath.Join(project.SourceOriginalDir, "..", "import-records", runID)
	stageRel := filepath.ToSlash(filepath.Join(recordRoot, "replacement-stage", project.ManuscriptDir))
	backupRel := filepath.ToSlash(filepath.Join(recordRoot, "replacement-backup"))
	stageDir := p.Path(filepath.FromSlash(stageRel))
	backupDir := p.Path(filepath.FromSlash(backupRel))
	if err := stageReplacement(stageDir, plan.Chapters()); err != nil {
		return nil, err
	}
	journal := recovery.Journal{Version: 1, Kind: "import-replacement", RunID: runID, State: recovery.StatePrepared, StageDir: stageRel, BackupDir: backupRel, TargetHash: plan.SourceSignature}
	if err := recovery.Write(p.Dir, journal); err != nil {
		return nil, err
	}
	journal.State = recovery.StateInstalling
	if err := recovery.Write(p.Dir, journal); err != nil {
		return nil, err
	}
	if err := installReplacement(p, stageDir, backupDir); err != nil {
		return nil, err
	}
	journal.State = recovery.StateFilesInstalled
	if err := recovery.Write(p.Dir, journal); err != nil {
		return nil, err
	}
	if _, err := syncmanuscript.Commit(p, plan); err != nil {
		return nil, err
	}
	journal.State = recovery.StateDatabaseCommitted
	if err := recovery.Write(p.Dir, journal); err != nil {
		return nil, err
	}
	// Generated JSONL remains canonical history and may now be stale. Its
	// dependency invalidation is a later phase, so do not destructively reset
	// it or rebuild a projection that could incorrectly treat old citations as
	// current during this replacement transaction.
	journal.State = recovery.StateComplete
	if err := recovery.Write(p.Dir, journal); err != nil {
		return nil, err
	}
	if err := os.RemoveAll(stageDir); err != nil {
		return nil, err
	}
	if err := os.RemoveAll(backupDir); err != nil {
		return nil, err
	}
	return plan, nil
}

func stageReplacement(dir string, chapters []*manuscript.Chapter) error {
	if err := pathpolicy.CheckTree(dir); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "chapters"), 0o755); err != nil {
		return err
	}
	toc := manuscript.TOC{Version: 1}
	for _, chapter := range chapters {
		if err := validateCanonicalChapterPath(chapter.File); err != nil {
			return err
		}
		if err := manuscript.WriteChapter(dir, chapter); err != nil {
			return err
		}
		toc.Chapters = append(toc.Chapters, manuscript.TOCEntry{ID: chapter.ID, Order: chapter.Order, Title: chapter.Title, File: chapter.File, SourceKey: chapter.SourceKey})
	}
	return manuscript.SaveTOC(filepath.Join(dir, "toc.toml"), toc)
}

func installReplacement(p *project.Project, stageDir, backupDir string) error {
	chaptersDir, tocPath := p.Path(project.ChaptersDir), p.Path(project.TOCPath)
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return err
	}
	if _, err := moveIfExists(chaptersDir, filepath.Join(backupDir, "chapters")); err != nil {
		return err
	}
	if _, err := moveIfExists(tocPath, filepath.Join(backupDir, "toc.toml")); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(stageDir, "chapters"), chaptersDir); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(stageDir, "toc.toml"), tocPath); err != nil {
		return err
	}
	return nil
}
