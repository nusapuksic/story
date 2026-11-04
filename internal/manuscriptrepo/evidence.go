package manuscriptrepo

import (
	"database/sql"
	"errors"
	"fmt"
)

// ParagraphReference pins evidence to immutable paragraph and source revisions.
// Resolving it later does not substitute the current text for historical prose.
type ParagraphReference struct {
	ParagraphID         string `json:"paragraph_id"`
	ParagraphRevisionID string `json:"paragraph_revision_id"`
	SourceRevisionID    string `json:"source_revision_id"`
	ChapterID           string `json:"chapter_id"`
	Ordinal             int    `json:"ordinal"`
	Text                string `json:"text"`
	BlockType           string `json:"block_type"`
}

// EvidenceChapter is the synchronized chapter scope, including empty chapters.
type EvidenceChapter struct {
	ID               string `json:"id"`
	Order            int    `json:"order"`
	Title            string `json:"title"`
	File             string `json:"file"`
	SourceRevisionID string `json:"source_revision_id"`
}

// EvidenceSnapshot reads one committed snapshot without consulting the index.
func (r *Repository) EvidenceSnapshot() ([]EvidenceChapter, []ParagraphReference, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	const current = `WITH latest_sync AS (SELECT id FROM sync_runs WHERE status = 'committed' ORDER BY committed_at DESC, id DESC LIMIT 1), current AS (
	 SELECT cr.chapter_id, cr.ordinal, cr.title, cr.file, cr.source_revision_id FROM chapter_revisions cr
	 WHERE (EXISTS (SELECT 1 FROM latest_sync) AND EXISTS (SELECT 1 FROM sync_run_chapters sc JOIN latest_sync ls ON sc.sync_run_id = ls.id WHERE sc.chapter_id = cr.chapter_id AND sc.source_revision_id = cr.source_revision_id))
	 OR (NOT EXISTS (SELECT 1 FROM latest_sync) AND cr.id = (SELECT cr2.id FROM chapter_revisions cr2 WHERE cr2.chapter_id = cr.chapter_id ORDER BY cr2.created_at DESC, cr2.id DESC LIMIT 1) AND EXISTS (SELECT 1 FROM chapters c WHERE c.id = cr.chapter_id AND c.retired_at IS NULL))
	) `
	rows, err := tx.Query(current + `SELECT chapter_id, ordinal, title, file, source_revision_id FROM current ORDER BY ordinal, chapter_id`)
	if err != nil {
		return nil, nil, err
	}
	chapters := []EvidenceChapter{}
	for rows.Next() {
		var ch EvidenceChapter
		if err := rows.Scan(&ch.ID, &ch.Order, &ch.Title, &ch.File, &ch.SourceRevisionID); err != nil {
			rows.Close()
			return nil, nil, err
		}
		chapters = append(chapters, ch)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, nil, err
	}
	rows, err = tx.Query(current + `SELECT bo.paragraph_id, bo.paragraph_revision_id, bo.source_revision_id, bo.chapter_id, bo.ordinal, pr.text, pr.block_type FROM current c JOIN block_occurrences bo ON bo.chapter_id = c.chapter_id AND bo.source_revision_id = c.source_revision_id JOIN paragraph_revisions pr ON pr.id = bo.paragraph_revision_id ORDER BY c.ordinal, bo.ordinal`)
	if err != nil {
		return nil, nil, err
	}
	refs := []ParagraphReference{}
	for rows.Next() {
		var ref ParagraphReference
		if err := rows.Scan(&ref.ParagraphID, &ref.ParagraphRevisionID, &ref.SourceRevisionID, &ref.ChapterID, &ref.Ordinal, &ref.Text, &ref.BlockType); err != nil {
			rows.Close()
			return nil, nil, err
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return chapters, refs, nil
}

// ResolveParagraphRevision resolves an issued citation including its occurrence.
func (r *Repository) ResolveParagraphRevision(paragraphID, revisionID, sourceID string) (ParagraphReference, error) {
	var ref ParagraphReference
	err := r.db.QueryRow(`SELECT bo.paragraph_id, bo.paragraph_revision_id, bo.source_revision_id, bo.chapter_id, bo.ordinal, pr.text, pr.block_type FROM block_occurrences bo JOIN paragraph_revisions pr ON pr.id = bo.paragraph_revision_id WHERE bo.paragraph_id = ? AND bo.paragraph_revision_id = ? AND bo.source_revision_id = ?`, paragraphID, revisionID, sourceID).Scan(&ref.ParagraphID, &ref.ParagraphRevisionID, &ref.SourceRevisionID, &ref.ChapterID, &ref.Ordinal, &ref.Text, &ref.BlockType)
	if errors.Is(err, sql.ErrNoRows) {
		return ParagraphReference{}, ErrNotFound
	}
	if err != nil {
		return ParagraphReference{}, fmt.Errorf("resolve paragraph revision: %w", err)
	}
	return ref, nil
}
