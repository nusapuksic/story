package manuscriptrepo

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/manuscript"
)

// Timestamps are UTC RFC3339Nano, whose fractional seconds have variable
// width. Compare the fraction numerically so .1Z sorts before .11Z.
const currentSyncOrder = `substr(committed_at, 1, 19) DESC, CAST(substr(committed_at, 20) AS REAL) DESC, id DESC`

// SyncInput is a fully reconciled manuscript snapshot. Callers must assign an
// existing paragraph ID only when their matching policy has established that
// the identity is unambiguous; new blocks receive IDs before this boundary.
type SyncInput struct {
	Signature             string
	MatchingPolicyVersion string
	Summary               any
	Chapters              []*manuscript.Chapter
}

// SyncResult describes whether a source snapshot changed durable state.
type SyncResult struct {
	RunID     string
	Committed bool
}

// CurrentSignature returns the signature of the committed reconciliation
// snapshot, or an empty string for the import baseline.
func (r *Repository) CurrentSignature() (string, error) {
	var signature string
	err := r.db.QueryRow(`SELECT COALESCE(NULLIF(content_signature, ''), input_signature) FROM sync_runs WHERE status = 'committed' ORDER BY ` + currentSyncOrder + ` LIMIT 1`).Scan(&signature)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read current sync signature: %w", err)
	}
	return signature, nil
}

// CommitSync writes a complete reconciled snapshot as one SQLite transaction.
// A prepared run is the durable journal entry: a process can only expose a
// snapshot once its run is committed, so a crash cannot serve partial edits.
func (r *Repository) CommitSync(input SyncInput) (SyncResult, error) {
	if strings.TrimSpace(input.Signature) == "" || strings.TrimSpace(input.MatchingPolicyVersion) == "" || len(input.Chapters) == 0 {
		return SyncResult{}, errors.New("commit manuscript sync: signature, matching policy, and chapters are required")
	}
	summary, err := json.Marshal(input.Summary)
	if err != nil {
		return SyncResult{}, fmt.Errorf("commit manuscript sync: encode summary: %w", err)
	}
	tx, err := r.db.Begin()
	if err != nil {
		return SyncResult{}, fmt.Errorf("commit manuscript sync: begin transaction: %w", err)
	}
	defer tx.Rollback()

	var previousRun, previousContent string
	err = tx.QueryRow(`SELECT id, COALESCE(NULLIF(content_signature, ''), input_signature) FROM sync_runs WHERE status = 'committed' ORDER BY `+currentSyncOrder+` LIMIT 1`).Scan(&previousRun, &previousContent)
	if err == nil && previousContent == input.Signature {
		if err := tx.Commit(); err != nil {
			return SyncResult{}, err
		}
		return SyncResult{RunID: previousRun}, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return SyncResult{}, fmt.Errorf("commit manuscript sync: read current run: %w", err)
	}
	// input_signature remains the unique operation key for compatibility.
	// Reverting to historical content is a new transition from the current
	// snapshot, rather than a retry of that historical publication.
	operationKey := input.Signature
	var used int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sync_runs WHERE input_signature = ?`, operationKey).Scan(&used); err != nil {
		return SyncResult{}, err
	}
	if used != 0 {
		digest := sha256.Sum256([]byte(previousRun + "\x00" + input.Signature))
		operationKey = fmt.Sprintf("sync-transition:%x", digest)
	}

	runID := "sync-" + ids.NewULID()
	now := nowUTC()
	if _, err := tx.Exec(`INSERT INTO sync_runs(id, input_signature, content_signature, matching_policy_version, status, summary_json, created_at) VALUES (?, ?, ?, ?, 'prepared', ?, ?)`, runID, operationKey, input.Signature, input.MatchingPolicyVersion, string(summary), now); err != nil {
		return SyncResult{}, fmt.Errorf("commit manuscript sync: journal prepared run: %w", err)
	}

	currentParagraphs, err := paragraphIDs(tx)
	if err != nil {
		return SyncResult{}, err
	}
	presentParagraphs := make(map[string]bool)
	seenChapters := make(map[string]bool)
	seenParagraphs := make(map[string]bool)
	for _, chapter := range input.Chapters {
		if err := validateSyncChapter(chapter, seenChapters, seenParagraphs); err != nil {
			return SyncResult{}, err
		}
		seenChapters[chapter.ID] = true
		sourceID := "source-" + ids.NewULID()
		chapterRevisionID := "chapter-revision-" + ids.NewULID()
		bytes := baselineBytes(chapter)
		if _, err := tx.Exec(`INSERT INTO source_revisions(id, source_key, source_path, source_bytes, byte_hash, normalized_text_hash, parse_policy_version, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, sourceID, chapter.SourceKey, chapter.File, bytes, manuscript.TextHash(string(bytes)), manuscript.TextHash(normalize(string(bytes))), input.MatchingPolicyVersion, now); err != nil {
			return SyncResult{}, fmt.Errorf("commit manuscript sync: store source %s: %w", chapter.ID, err)
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO chapters(id, created_at) VALUES (?, ?)`, chapter.ID, now); err != nil {
			return SyncResult{}, err
		}
		if _, err := tx.Exec(`UPDATE chapters SET retired_at = NULL WHERE id = ?`, chapter.ID); err != nil {
			return SyncResult{}, err
		}
		if _, err := tx.Exec(`INSERT INTO chapter_revisions(id, chapter_id, source_revision_id, ordinal, title, file, source_key, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, chapterRevisionID, chapter.ID, sourceID, chapter.Order, chapter.Title, chapter.File, chapter.SourceKey, now); err != nil {
			return SyncResult{}, fmt.Errorf("commit manuscript sync: store chapter %s: %w", chapter.ID, err)
		}
		if _, err := tx.Exec(`INSERT INTO sync_run_chapters(sync_run_id, chapter_id, source_revision_id) VALUES (?, ?, ?)`, runID, chapter.ID, sourceID); err != nil {
			return SyncResult{}, err
		}
		byteOffset := 0
		for ordinal, block := range chapter.Blocks {
			start, end := byteOffset, byteOffset+len(block.Text)
			byteOffset = end + 2
			var paragraphID, revisionID any
			if block.Type.Citable() {
				presentParagraphs[block.ParagraphID] = true
				if _, exists := currentParagraphs[block.ParagraphID]; !exists {
					if _, err := tx.Exec(`INSERT INTO paragraphs(id, created_at) VALUES (?, ?)`, block.ParagraphID, now); err != nil {
						return SyncResult{}, fmt.Errorf("commit manuscript sync: create paragraph %s: %w", block.ParagraphID, err)
					}
				}
				if _, err := tx.Exec(`UPDATE paragraphs SET retired_at = NULL WHERE id = ?`, block.ParagraphID); err != nil {
					return SyncResult{}, err
				}
				rev, err := latestParagraphRevision(tx, block.ParagraphID)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return SyncResult{}, err
				}
				if errors.Is(err, sql.ErrNoRows) || rev.text != block.Text || rev.blockType != string(block.Type) {
					rev.id = "paragraph-revision-" + ids.NewULID()
					if _, err := tx.Exec(`INSERT INTO paragraph_revisions(id, paragraph_id, text, text_hash, block_type, created_at) VALUES (?, ?, ?, ?, ?, ?)`, rev.id, block.ParagraphID, block.Text, manuscript.TextHash(block.Text), string(block.Type), now); err != nil {
						return SyncResult{}, fmt.Errorf("commit manuscript sync: create paragraph revision %s: %w", block.ParagraphID, err)
					}
				}
				paragraphID, revisionID = block.ParagraphID, rev.id
			}
			if _, err := tx.Exec(`INSERT INTO block_occurrences(source_revision_id, chapter_id, ordinal, block_type, paragraph_id, paragraph_revision_id, byte_start, byte_end, line_start, line_end, text) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, sourceID, chapter.ID, ordinal+1, string(block.Type), paragraphID, revisionID, start, end, block.LineStart, block.LineEnd, block.Text); err != nil {
				return SyncResult{}, fmt.Errorf("commit manuscript sync: store occurrence %s/%d: %w", chapter.ID, ordinal+1, err)
			}
		}
	}
	for paragraphID := range currentParagraphs {
		if !presentParagraphs[paragraphID] {
			if _, err := tx.Exec(`UPDATE paragraphs SET retired_at = COALESCE(retired_at, ?) WHERE id = ?`, now, paragraphID); err != nil {
				return SyncResult{}, err
			}
		}
	}
	for chapterID := range currentChapters(tx) {
		if !seenChapters[chapterID] {
			if _, err := tx.Exec(`UPDATE chapters SET retired_at = COALESCE(retired_at, ?) WHERE id = ?`, now, chapterID); err != nil {
				return SyncResult{}, err
			}
		}
	}
	if _, err := tx.Exec(`UPDATE sync_runs SET status = 'committed', committed_at = ? WHERE id = ?`, now, runID); err != nil {
		return SyncResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return SyncResult{}, fmt.Errorf("commit manuscript sync: commit snapshot: %w", err)
	}
	return SyncResult{RunID: runID, Committed: true}, nil
}

type paragraphRevision struct{ id, text, blockType string }

func latestParagraphRevision(tx *sql.Tx, paragraphID string) (paragraphRevision, error) {
	var rev paragraphRevision
	err := tx.QueryRow(`SELECT id, text, block_type FROM paragraph_revisions WHERE paragraph_id = ? ORDER BY substr(created_at, 1, 19) DESC, CAST(substr(created_at, 20) AS REAL) DESC, id DESC LIMIT 1`, paragraphID).Scan(&rev.id, &rev.text, &rev.blockType)
	return rev, err
}

func paragraphIDs(tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.Query(`SELECT id FROM paragraphs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

func currentChapters(tx *sql.Tx) map[string]bool {
	rows, err := tx.Query(`SELECT id FROM chapters WHERE retired_at IS NULL`)
	if err != nil {
		return map[string]bool{}
	}
	defer rows.Close()
	chapters := make(map[string]bool)
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			chapters[id] = true
		}
	}
	return chapters
}

func validateSyncChapter(chapter *manuscript.Chapter, chapters, paragraphs map[string]bool) error {
	if chapter == nil || strings.TrimSpace(chapter.ID) == "" || chapter.Order <= 0 || strings.TrimSpace(chapter.File) == "" || chapters[chapter.ID] {
		return errors.New("commit manuscript sync: invalid or duplicate chapter")
	}
	for _, block := range chapter.Blocks {
		if block.Type.Citable() {
			if strings.TrimSpace(block.ParagraphID) == "" || paragraphs[block.ParagraphID] {
				return errors.New("commit manuscript sync: citable blocks require unique paragraph IDs")
			}
			paragraphs[block.ParagraphID] = true
		}
	}
	return nil
}

// SortChapters returns a stable order for callers constructing snapshots.
func SortChapters(chapters []*manuscript.Chapter) {
	sort.Slice(chapters, func(i, j int) bool { return chapters[i].Order < chapters[j].Order })
}
