package manuscriptrepo

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/manuscript"
)

// StoreBaseline records the first durable source snapshot for imported
// chapters. Import code supplies IDs it has assigned deterministically; this
// repository never accepts identifiers from a model or reconstructs them from
// text. A later edit/reconciliation path must create revisions explicitly.
func (r *Repository) StoreBaseline(chapters []*manuscript.Chapter) error {
	if len(chapters) == 0 {
		return fmt.Errorf("store durable baseline: at least one chapter is required")
	}
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("store durable baseline: begin transaction: %w", err)
	}
	defer tx.Rollback()
	var existing int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM chapter_revisions`).Scan(&existing); err != nil {
		return err
	}
	if existing != 0 {
		return fmt.Errorf("store durable baseline: %w", ErrInvalidState)
	}
	seenChapters, seenParagraphs := map[string]bool{}, map[string]bool{}
	for _, chapter := range chapters {
		if strings.TrimSpace(chapter.ID) == "" || chapter.Order <= 0 || strings.TrimSpace(chapter.File) == "" {
			return fmt.Errorf("store durable baseline: invalid chapter")
		}
		if seenChapters[chapter.ID] {
			return fmt.Errorf("store durable baseline: duplicate chapter %q", chapter.ID)
		}
		seenChapters[chapter.ID] = true
		sourceID, chapterRevisionID := "source-"+ids.NewULID(), "chapter-revision-"+ids.NewULID()
		now := nowUTC()
		bytes := baselineBytes(chapter)
		if _, err := tx.Exec(`INSERT INTO source_revisions(id, source_key, source_path, source_bytes, byte_hash, normalized_text_hash, parse_policy_version, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, sourceID, chapter.SourceKey, chapter.File, bytes, manuscript.TextHash(string(bytes)), manuscript.TextHash(normalize(string(bytes))), "baseline-v1", now); err != nil {
			return fmt.Errorf("store durable baseline source %s: %w", chapter.ID, err)
		}
		if _, err := tx.Exec(`INSERT INTO chapters(id, created_at) VALUES (?, ?)`, chapter.ID, now); err != nil {
			return fmt.Errorf("store durable baseline chapter %s: %w", chapter.ID, err)
		}
		if _, err := tx.Exec(`INSERT INTO chapter_revisions(id, chapter_id, source_revision_id, ordinal, title, file, source_key, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, chapterRevisionID, chapter.ID, sourceID, chapter.Order, chapter.Title, chapter.File, chapter.SourceKey, now); err != nil {
			return err
		}
		byteOffset := 0
		for ordinal, block := range chapter.Blocks {
			text := block.Text
			start, end := byteOffset, byteOffset+len(text)
			byteOffset = end + 2
			var paragraphID, revisionID any
			if block.Type.Citable() {
				if strings.TrimSpace(block.ParagraphID) == "" {
					return fmt.Errorf("store durable baseline: citable block %d in %s has no paragraph ID", ordinal+1, chapter.ID)
				}
				if seenParagraphs[block.ParagraphID] {
					return fmt.Errorf("store durable baseline: duplicate paragraph %q", block.ParagraphID)
				}
				seenParagraphs[block.ParagraphID] = true
				revID := "paragraph-revision-" + ids.NewULID()
				if _, err := tx.Exec(`INSERT INTO paragraphs(id, created_at) VALUES (?, ?)`, block.ParagraphID, now); err != nil {
					return err
				}
				if _, err := tx.Exec(`INSERT INTO paragraph_revisions(id, paragraph_id, text, text_hash, block_type, created_at) VALUES (?, ?, ?, ?, ?, ?)`, revID, block.ParagraphID, text, manuscript.TextHash(text), string(block.Type), now); err != nil {
					return err
				}
				paragraphID, revisionID = block.ParagraphID, revID
			}
			if _, err := tx.Exec(`INSERT INTO block_occurrences(source_revision_id, chapter_id, ordinal, block_type, paragraph_id, paragraph_revision_id, byte_start, byte_end, line_start, line_end, text) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, sourceID, chapter.ID, ordinal+1, string(block.Type), paragraphID, revisionID, start, end, block.LineStart, block.LineEnd, text); err != nil {
				return fmt.Errorf("store durable baseline occurrence %s/%d: %w", chapter.ID, ordinal+1, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store durable baseline: commit: %w", err)
	}
	return nil
}

// CurrentChapters reconstructs the currently synchronized manuscript for a
// disposable projection. It returns no chapters before the first baseline.
func (r *Repository) CurrentChapters() ([]*manuscript.Chapter, error) {
	// Once explicit synchronization has run, the committed sync journal is the
	// authoritative current-snapshot pointer. Older import baselines predate
	// that journal and retain the legacy query as a compatibility fallback.
	var runID string
	err := r.db.QueryRow(`SELECT id FROM sync_runs WHERE status = 'committed' ORDER BY committed_at DESC, id DESC LIMIT 1`).Scan(&runID)
	if err == nil {
		return r.chaptersForSyncRun(runID)
	}
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("read current durable sync run: %w", err)
	}
	rows, err := r.db.Query(`SELECT cr.chapter_id, cr.ordinal, cr.title, cr.file, cr.source_key, cr.source_revision_id FROM chapter_revisions cr JOIN (SELECT chapter_id, MAX(created_at) AS latest FROM chapter_revisions GROUP BY chapter_id) current ON current.chapter_id = cr.chapter_id AND current.latest = cr.created_at WHERE EXISTS (SELECT 1 FROM chapters c WHERE c.id = cr.chapter_id AND c.retired_at IS NULL) ORDER BY cr.ordinal`)
	if err != nil {
		return nil, fmt.Errorf("read current durable chapters: %w", err)
	}
	// The repository intentionally has one SQLite connection. Fully consume
	// and close this cursor before querying each chapter's block occurrences;
	// otherwise the nested query waits forever for the held connection.
	type currentChapter struct {
		chapter  manuscript.Chapter
		sourceID string
	}
	current := []currentChapter{}
	for rows.Next() {
		var ch manuscript.Chapter
		var sourceID string
		if err := rows.Scan(&ch.ID, &ch.Order, &ch.Title, &ch.File, &ch.SourceKey, &sourceID); err != nil {
			rows.Close()
			return nil, err
		}
		current = append(current, currentChapter{chapter: ch, sourceID: sourceID})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	chapters := make([]*manuscript.Chapter, 0, len(current))
	for _, entry := range current {
		blocks, err := r.currentBlocks(entry.sourceID, entry.chapter.ID)
		if err != nil {
			return nil, err
		}
		entry.chapter.Blocks = blocks
		chapters = append(chapters, &entry.chapter)
	}
	sort.Slice(chapters, func(i, j int) bool { return chapters[i].Order < chapters[j].Order })
	return chapters, nil
}

func (r *Repository) chaptersForSyncRun(runID string) ([]*manuscript.Chapter, error) {
	rows, err := r.db.Query(`SELECT cr.chapter_id, cr.ordinal, cr.title, cr.file, cr.source_key, scr.source_revision_id
		FROM sync_run_chapters scr
		JOIN chapter_revisions cr ON cr.chapter_id = scr.chapter_id AND cr.source_revision_id = scr.source_revision_id
		WHERE scr.sync_run_id = ? ORDER BY cr.ordinal`, runID)
	if err != nil {
		return nil, fmt.Errorf("read current durable sync chapters: %w", err)
	}
	defer rows.Close()
	type currentChapter struct {
		chapter  manuscript.Chapter
		sourceID string
	}
	current := []currentChapter{}
	for rows.Next() {
		var ch manuscript.Chapter
		var sourceID string
		if err := rows.Scan(&ch.ID, &ch.Order, &ch.Title, &ch.File, &ch.SourceKey, &sourceID); err != nil {
			return nil, err
		}
		current = append(current, currentChapter{chapter: ch, sourceID: sourceID})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	chapters := make([]*manuscript.Chapter, 0, len(current))
	for _, entry := range current {
		blocks, err := r.currentBlocks(entry.sourceID, entry.chapter.ID)
		if err != nil {
			return nil, err
		}
		entry.chapter.Blocks = blocks
		chapters = append(chapters, &entry.chapter)
	}
	return chapters, nil
}

func (r *Repository) currentBlocks(sourceID, chapterID string) ([]manuscript.Block, error) {
	rows, err := r.db.Query(`SELECT block_type, paragraph_id, text, line_start, line_end FROM block_occurrences WHERE source_revision_id = ? AND chapter_id = ? ORDER BY ordinal`, sourceID, chapterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	blocks := []manuscript.Block{}
	for rows.Next() {
		var typ, text string
		var paragraphID sql.NullString
		var start, end int
		if err := rows.Scan(&typ, &paragraphID, &text, &start, &end); err != nil {
			return nil, err
		}
		block := manuscript.Block{Type: manuscript.BlockType(typ), Text: text, LineStart: start, LineEnd: end}
		if paragraphID.Valid {
			block.ParagraphID = paragraphID.String
		}
		blocks = append(blocks, block)
	}
	return blocks, rows.Err()
}

func baselineBytes(chapter *manuscript.Chapter) []byte {
	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(chapter.Title)
	b.WriteString("\n")
	for _, block := range chapter.Blocks {
		b.WriteString("\n")
		b.WriteString(block.Text)
		b.WriteString("\n")
	}
	return []byte(b.String())
}

func normalize(text string) string { return strings.ReplaceAll(text, "\r\n", "\n") }
