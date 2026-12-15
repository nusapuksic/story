package manuscript

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nusapuksic/story/internal/pathpolicy"
)

// paragraphMarkerFmt is the legacy paragraph identifier comment format.
// New canonical Markdown is intentionally clean: durable storage owns IDs.
const paragraphMarkerFmt = "<!-- story:paragraph id=%q -->"

var paragraphMarkerRe = regexp.MustCompile(`^<!-- story:paragraph id="(p-[0-9A-HJKMNP-TV-Z]+)" -->$`)

// StripLegacyParagraphMarkers removes only complete, recognized Story marker
// lines. It preserves every other byte, including line-ending style and
// unrelated comments, so it is safe for legacy migration staging.
func StripLegacyParagraphMarkers(data []byte) ([]byte, int) {
	lines := strings.SplitAfter(string(data), "\n")
	var out strings.Builder
	removed := 0
	for _, line := range lines {
		bare := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if paragraphMarkerRe.MatchString(bare) {
			removed++
			continue
		}
		out.WriteString(line)
	}
	return []byte(out.String()), removed
}

// Render produces the canonical Markdown text of a chapter and records the
// 1-based line range of each block's text in the rendered file.
func Render(ch *Chapter) string {
	var b strings.Builder
	line := 1
	writeLine := func(s string) {
		b.WriteString(s)
		b.WriteString("\n")
		line++
	}
	writeLine("# " + ch.Title)
	for i := range ch.Blocks {
		blk := &ch.Blocks[i]
		writeLine("")
		blk.LineStart = line
		for _, l := range strings.Split(blk.Text, "\n") {
			writeLine(l)
		}
		blk.LineEnd = line - 1
	}
	return b.String()
}

// WriteChapter atomically writes the canonical chapter file under dir.
func WriteChapter(dir string, ch *Chapter) error {
	path, err := pathpolicy.Resolve(dir, ch.File)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".chapter.*.md")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(Render(ch)); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// LoadChapter parses clean or legacy-marker canonical Markdown. Clean files
// leave ParagraphID empty because the durable manuscript repository owns
// identities. Legacy marker comments are accepted so existing projects remain
// readable during migration.
func LoadChapter(manuscriptDir string, entry TOCEntry, sceneBreakMarkers []string) (*Chapter, error) {
	return loadChapter(manuscriptDir, entry, sceneBreakMarkers, false)
}

// LoadChapterLegacy reads a v0.1 marker-based canonical chapter. It is for
// migration and compatibility callers that need the embedded historical IDs;
// new v0.2 canonical Markdown must use LoadChapter plus durable identities.
func LoadChapterLegacy(manuscriptDir string, entry TOCEntry, sceneBreakMarkers []string) (*Chapter, error) {
	return loadChapter(manuscriptDir, entry, sceneBreakMarkers, true)
}

func loadChapter(manuscriptDir string, entry TOCEntry, sceneBreakMarkers []string, requireIDs bool) (*Chapter, error) {
	path, err := pathpolicy.Resolve(manuscriptDir, entry.File)
	if err != nil {
		return nil, fmt.Errorf("load chapter %s: %w", entry.ID, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load chapter %s: %w", entry.ID, err)
	}
	markers := make(map[string]bool, len(sceneBreakMarkers))
	for _, m := range sceneBreakMarkers {
		markers[m] = true
	}

	ch := &Chapter{ID: entry.ID, Order: entry.Order, Title: entry.Title, File: entry.File, SourceKey: entry.SourceKey}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")

	var (
		cur       []string
		curStart  int
		pendingID string
		sawTitle  bool
	)
	flush := func(end int) {
		if len(cur) == 0 {
			return
		}
		text := strings.Join(cur, "\n")
		cur = nil
		blk := Block{Text: text, LineStart: curStart, LineEnd: end}
		if headingRe.MatchString(text) && !strings.Contains(text, "\n") {
			blk.Type = BlockHeading
		} else {
			blk.Type = classify(text, markers)
		}
		if blk.Type.Citable() {
			blk.ParagraphID = pendingID
		}
		pendingID = ""
		ch.Blocks = append(ch.Blocks, blk)
	}
	for i, line := range lines {
		n := i + 1
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			flush(n - 1)
			continue
		}
		if m := paragraphMarkerRe.FindStringSubmatch(line); m != nil {
			flush(n - 1)
			pendingID = m[1]
			continue
		}
		if !sawTitle {
			if m := titleLineRe.FindStringSubmatch(line); m != nil {
				sawTitle = true
				continue
			}
		}
		if len(cur) == 0 {
			curStart = n
		}
		cur = append(cur, line)
	}
	flush(len(lines))

	for _, blk := range ch.Blocks {
		if requireIDs && blk.Type.Citable() && blk.ParagraphID == "" {
			return nil, fmt.Errorf("load chapter %s: %s: citable block at line %d has no paragraph identifier", entry.ID, path, blk.LineStart)
		}
	}
	return ch, nil
}
