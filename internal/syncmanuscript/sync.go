// Package syncmanuscript reconciles author-edited clean Markdown with the
// durable paragraph identity store. It deliberately prefers a conflict over
// a guessed identity.
package syncmanuscript

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/project"
)

const MatchingPolicyVersion = "sync-v1"

// ErrConflict means the input needs an explicit reconciliation resolution.
// No durable state is changed when a plan has conflicts.
var ErrConflict = errors.New("manuscript reconciliation conflict")

type Conflict struct {
	ChapterID string `json:"chapter_id"`
	Kind      string `json:"kind"`
	Message   string `json:"message"`
}

type Summary struct {
	Chapters   int  `json:"chapters"`
	Paragraphs int  `json:"paragraphs"`
	Preserved  int  `json:"preserved"`
	Revised    int  `json:"revised"`
	Inserted   int  `json:"inserted"`
	Deleted    int  `json:"deleted"`
	Conflicts  int  `json:"conflicts"`
	Unchanged  bool `json:"unchanged"`
}

type Plan struct {
	SourceSignature string     `json:"source_signature"`
	MatchingPolicy  string     `json:"matching_policy_version"`
	Summary         Summary    `json:"summary"`
	Conflicts       []Conflict `json:"conflicts,omitempty"`
	chapters        []*manuscript.Chapter
}

// BuildPlan reads the author-controlled TOC and Markdown without modifying
// them. Its stable source signature binds any later resolution/commit to this
// exact parsed snapshot.
func BuildPlan(p *project.Project) (*Plan, error) {
	toc, err := manuscript.LoadTOC(p.Path(project.TOCPath))
	if err != nil {
		return nil, err
	}
	incoming := make([]*manuscript.Chapter, 0, len(toc.Chapters))
	metadataConflicts := []Conflict{}
	for i, entry := range toc.Chapters {
		if i > 0 && entry.Order <= toc.Chapters[i-1].Order {
			metadataConflicts = append(metadataConflicts, Conflict{ChapterID: entry.ID, Kind: "toc_order_conflict", Message: "TOC entries and their order values disagree; align the entry sequence and unique increasing order values, then run sync again"})
		}
		chapterPath, err := pathpolicy.Resolve(p.Path(project.ManuscriptDir), entry.File)
		if err != nil {
			return nil, err
		}
		raw, err := os.ReadFile(chapterPath)
		if err != nil {
			return nil, err
		}
		title, _ := manuscript.ParseSource(string(raw), p.Config.Manuscript.SceneBreakMarkers)
		if title != "" && title != entry.Title {
			metadataConflicts = append(metadataConflicts, Conflict{ChapterID: entry.ID, Kind: "chapter_title_conflict", Message: "the Markdown title and TOC title disagree; explicitly align both titles, then run sync again"})
		}
		ch, err := manuscript.LoadChapter(p.Path(project.ManuscriptDir), entry, p.Config.Manuscript.SceneBreakMarkers)
		if err != nil {
			return nil, err
		}
		incoming = append(incoming, ch)
	}
	plan, err := BuildPlanForChapters(p, incoming)
	if err != nil {
		return nil, err
	}
	plan.Conflicts = append(plan.Conflicts, metadataConflicts...)
	plan.Summary.Conflicts = len(plan.Conflicts)
	if len(plan.Conflicts) > 0 {
		plan.Summary.Unchanged = false
	}
	return plan, nil
}

// BuildPlanForChapters applies the same conservative matcher to parsed source
// supplied by an importer. Paragraph IDs in the supplied values are ignored:
// only the durable snapshot may preserve an identity.
func BuildPlanForChapters(p *project.Project, incoming []*manuscript.Chapter) (*Plan, error) {
	incoming = cloneWithoutParagraphIDs(incoming)
	repo, err := manuscriptrepo.OpenReadOnly(p.Path(project.StoryDBPath))
	if err != nil {
		return nil, err
	}
	defer repo.Close()
	current, err := repo.CurrentChapters()
	if err != nil {
		return nil, err
	}
	plan := &Plan{SourceSignature: sourceSignature(incoming), MatchingPolicy: MatchingPolicyVersion, chapters: incoming}
	if len(current) == 0 {
		return nil, errors.New("sync manuscript: durable baseline is missing; migrate or import before syncing")
	}
	currentByID := make(map[string]*manuscript.Chapter, len(current))
	for _, ch := range current {
		currentByID[ch.ID] = ch
	}
	seenCurrent := make(map[string]bool)
	for _, next := range incoming {
		old, exists := currentByID[next.ID]
		if !exists {
			for i := range next.Blocks {
				if next.Blocks[i].Type.Citable() {
					next.Blocks[i].ParagraphID = ids.NewParagraphID()
					plan.Summary.Inserted++
					plan.Summary.Paragraphs++
				}
			}
			continue
		}
		seenCurrent[next.ID] = true
		reconcileChapter(old, next, &plan.Summary, &plan.Conflicts)
	}
	for _, old := range current {
		if !seenCurrent[old.ID] {
			for _, block := range old.Blocks {
				if block.Type.Citable() {
					plan.Summary.Deleted++
				}
			}
		}
	}
	plan.Summary.Chapters = len(incoming)
	plan.Summary.Conflicts = len(plan.Conflicts)
	if len(plan.Conflicts) == 0 {
		// Paragraph change counts do not cover headings, scene breaks, chapter
		// metadata, or chapter/paragraph moves. Compare the entire semantic
		// snapshot, including the import baseline before its first sync run.
		plan.Summary.Unchanged = sourceSignature(current) == plan.SourceSignature
	}
	return plan, nil
}

// Chapters returns the reconciled clean manuscript that is safe to stage for
// publication after a successful plan.
func (p *Plan) Chapters() []*manuscript.Chapter { return cloneChapters(p.chapters) }

// Commit persists an already inspected plan. It rejects conflicted plans;
// callers must rebuild after the files change, rather than applying a stale
// mapping to a different source revision.
func Commit(p *project.Project, plan *Plan) (manuscriptrepo.SyncResult, error) {
	if plan == nil {
		return manuscriptrepo.SyncResult{}, errors.New("sync manuscript: plan is required")
	}
	if len(plan.Conflicts) != 0 {
		return manuscriptrepo.SyncResult{}, fmt.Errorf("sync manuscript: %w", ErrConflict)
	}
	if plan.Summary.Unchanged {
		return manuscriptrepo.SyncResult{}, nil
	}
	if plan.SourceSignature != sourceSignature(plan.chapters) {
		return manuscriptrepo.SyncResult{}, errors.New("sync manuscript: source changed; rebuild the reconciliation plan")
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		return manuscriptrepo.SyncResult{}, err
	}
	defer repo.Close()
	return repo.CommitSync(manuscriptrepo.SyncInput{Signature: plan.SourceSignature, MatchingPolicyVersion: plan.MatchingPolicy, Summary: plan.Summary, Chapters: plan.chapters})
}

func reconcileChapter(old, next *manuscript.Chapter, summary *Summary, conflicts *[]Conflict) {
	oldBlocks, nextBlocks := citable(old), citable(next)
	// Exact positional equality is the anchor for no-op edits, including
	// duplicate text, and is intentionally evaluated before hash matching.
	if len(oldBlocks) == len(nextBlocks) {
		same := true
		for i := range oldBlocks {
			if oldBlocks[i].Type != nextBlocks[i].Type || oldBlocks[i].Text != nextBlocks[i].Text {
				same = false
				break
			}
		}
		if same {
			for i := range oldBlocks {
				nextBlocks[i].ParagraphID = oldBlocks[i].ParagraphID
				summary.Preserved++
				summary.Paragraphs++
			}
			return
		}
	}
	oldByKey, nextByKey := make(map[string][]*manuscript.Block), make(map[string][]*manuscript.Block)
	for _, block := range oldBlocks {
		oldByKey[blockKey(block)] = append(oldByKey[blockKey(block)], block)
	}
	for _, block := range nextBlocks {
		nextByKey[blockKey(block)] = append(nextByKey[blockKey(block)], block)
	}
	matchedOld, matchedNext := make(map[*manuscript.Block]bool), make(map[*manuscript.Block]bool)
	for key, olds := range oldByKey {
		news := nextByKey[key]
		if len(olds) == 1 && len(news) == 1 {
			news[0].ParagraphID = olds[0].ParagraphID
			matchedOld[olds[0]], matchedNext[news[0]] = true, true
			summary.Preserved++
			summary.Paragraphs++
		}
	}
	var unmatchedOld, unmatchedNext []*manuscript.Block
	for _, block := range oldBlocks {
		if !matchedOld[block] {
			unmatchedOld = append(unmatchedOld, block)
		}
	}
	for _, block := range nextBlocks {
		if !matchedNext[block] {
			unmatchedNext = append(unmatchedNext, block)
		}
	}
	if len(unmatchedOld) == 1 && len(unmatchedNext) == 1 {
		// A single unmatched pair has deterministic local context: it is an
		// edit, not a guessed pairing among duplicates.
		unmatchedNext[0].ParagraphID = unmatchedOld[0].ParagraphID
		summary.Revised++
		summary.Paragraphs++
		return
	}
	if len(unmatchedOld) != 0 && len(unmatchedNext) != 0 {
		*conflicts = append(*conflicts, Conflict{ChapterID: next.ID, Kind: "ambiguous_replacement", Message: "multiple unmatched paragraph blocks could be edits, splits, or merges; provide an explicit resolution"})
		return
	}
	for _, block := range unmatchedNext {
		block.ParagraphID = ids.NewParagraphID()
		summary.Inserted++
		summary.Paragraphs++
	}
	for range unmatchedOld {
		summary.Deleted++
	}
}

func citable(ch *manuscript.Chapter) []*manuscript.Block {
	blocks := make([]*manuscript.Block, 0)
	for i := range ch.Blocks {
		if ch.Blocks[i].Type.Citable() {
			blocks = append(blocks, &ch.Blocks[i])
		}
	}
	return blocks
}

func blockKey(block *manuscript.Block) string { return string(block.Type) + "\x00" + block.Text }

func sourceSignature(chapters []*manuscript.Chapter) string {
	type sourceBlock struct {
		Type manuscript.BlockType `json:"type"`
		Text string               `json:"text"`
	}
	type sourceChapter struct {
		ID                     string `json:"id"`
		Order                  int    `json:"order"`
		Title, File, SourceKey string
		Blocks                 []sourceBlock `json:"blocks"`
	}
	ordered := append([]*manuscript.Chapter(nil), chapters...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Order < ordered[j].Order })
	data := make([]sourceChapter, 0, len(ordered))
	for _, chapter := range ordered {
		value := sourceChapter{ID: chapter.ID, Order: chapter.Order, Title: chapter.Title, File: chapter.File, SourceKey: chapter.SourceKey}
		for _, block := range chapter.Blocks {
			value.Blocks = append(value.Blocks, sourceBlock{Type: block.Type, Text: strings.ReplaceAll(block.Text, "\r\n", "\n")})
		}
		data = append(data, value)
	}
	b, _ := json.Marshal(data)
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func cloneWithoutParagraphIDs(chapters []*manuscript.Chapter) []*manuscript.Chapter {
	cloned := cloneChapters(chapters)
	for _, chapter := range cloned {
		for i := range chapter.Blocks {
			chapter.Blocks[i].ParagraphID = ""
		}
	}
	return cloned
}

func cloneChapters(chapters []*manuscript.Chapter) []*manuscript.Chapter {
	cloned := make([]*manuscript.Chapter, 0, len(chapters))
	for _, chapter := range chapters {
		if chapter == nil {
			continue
		}
		value := *chapter
		value.Blocks = append([]manuscript.Block(nil), chapter.Blocks...)
		cloned = append(cloned, &value)
	}
	return cloned
}
