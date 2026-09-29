// Package prompts owns project-visible prompt templates and prompt loading.
package prompts

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	SceneBoundaries     = "scene-boundaries.md"
	SceneExtraction     = "scene-extraction.md"
	EntityResolution    = "entity-resolution.md"
	CharacterIdentities = "character-identities.md"
	PrincipalCharacters = "principal-characters.md"
	RecordVerification  = "record-verification.md"
	DecisionQuestions   = "decision-questions.md"
	ChapterSummary      = "chapter-summary.md"
	BookSummary         = "book-summary.md"
	CondenseEvidence    = "condense-evidence.md"
	AnswerQuestion      = "answer-question.md"
)

// Loaded is a prompt loaded from a project prompt file or embedded defaults.
type Loaded struct {
	Name        string
	Content     string
	Version     string
	FromDefault bool
}

type template struct {
	version string
	body    string
}

// SyncReport describes prompt files touched by SyncDefaults.
type SyncReport struct {
	Results []SyncResult
}

// SyncResult records one prompt default sync decision.
type SyncResult struct {
	Name            string
	PreviousVersion string
	CurrentVersion  string
	Action          string
}

const (
	SyncActionRestored = "restored"
	SyncActionUpdated  = "updated"
	SyncActionKept     = "kept"
)

var defaults = map[string]template{
	SceneBoundaries: {
		version: "scene-boundaries-v1",
		body: `You are a literary analyst. Identify where scene boundaries occur in manuscript excerpts.
A scene boundary occurs when there is a meaningful shift in time, location, point of view, or narrative focus.
Return only valid JSON matching the requested schema. Do not add commentary outside the JSON object.
Use only paragraph IDs that appear in the provided input. Do not invent identifiers.`,
	},
	SceneExtraction: {
		version: "scene-extraction-v3",
		body: `You are a literary analyst extracting structured scene cards from manuscript excerpts.
Return only valid JSON matching the requested schema. Do not add commentary outside the JSON object.
Cite only paragraph IDs that appear in the provided scene.
Omit unsupported fields rather than guessing.
Include 1-4 concise atomic factual claims in "claims": [{"statement":"...","evidence":["p-..."]}].
Each material factual statement in the title and summary must be represented by a claim.
Each claim must cite the supplied paragraph IDs that directly support it; do not invent citations.
The compiler links the card to its source scene by scene_id; do not invent a scene ID.
Do not add a top-level "evidence" field.`,
	},
	EntityResolution: {
		version: "entity-resolution-v2",
		body: `You are a literary analyst consolidating entity candidates already extracted into scene cards.
Return only valid JSON matching the requested schema. Do not add commentary outside the JSON object.
Use only the supplied reverse-index scene IDs and surface texts; do not invent new occurrences.
Preserve ambiguity: do not merge aliases unless the candidate evidence strongly supports one identity.
Flag likely typos or suspicious variants instead of silently correcting original surface text.`,
	},
	CharacterIdentities: {
		version: "character-identities-v1",
		body: `You are a literary analyst resolving book-level character identities from supplied canonical entity records and linked scene-card evidence.
Return only valid JSON matching the requested schema. Do not add commentary outside the JSON object.
Use every supplied source_entity_id exactly once, and never invent IDs.
Choose canonical names and aliases only from supplied entity names and aliases.
Preserve ambiguity: keep questionable merges separate or mark variants uncertain.`,
	},
	PrincipalCharacters: {
		version: "principal-characters-v1",
		body: `You are a literary analyst classifying book-level character roles from resolved character identities and linked scene evidence.
Return only valid JSON matching the requested schema. Do not add commentary outside the JSON object.
Classify narrative function rather than frequency. A brief structurally essential character may be principal, and a frequent secondary character may remain supporting.
Use only the supplied character_id candidates and scene IDs. Resolved identities and source entity groupings are fixed; do not regroup them or invent IDs.
Do not force a fixed number of principal characters.`,
	},
	RecordVerification: {
		version: "record-verification-v1",
		body: `You verify whether cited manuscript paragraphs support a proposed generated story record.
Return only valid JSON matching the requested schema. Do not add commentary outside the JSON object.
Distinguish explicit fact, reasonable inference, narrator fact, and character belief.
Mark records unsupported when the citations do not directly support the proposed statements.`,
	},
	DecisionQuestions: {
		version: "decision-questions-v1",
		body: `You write a small set of follow-up questions for a bounded decision model.
Return only JSON: {"questions":{"custom_name":{"type":"choice|noul","instructions":"...","criteria":...}}}.
Use at most four questions. Every question must be answerable only from the supplied state.
Use only option labels and evidence identifiers already supplied in the input.
Do not introduce facts, entities, citations, or candidate identifiers.
Questions must probe uncertainty in the first decision; they do not decide the answer themselves.`,
	},
	ChapterSummary: {
		version: "chapter-summary-v1",
		body: `You are a literary analyst summarizing a manuscript chapter.
Return only valid JSON matching the requested schema. Do not add commentary outside the JSON object.
Cite only paragraph IDs that appear in the provided input.
Preserve uncertainty and do not resolve intentionally unresolved questions.`,
	},
	BookSummary: {
		version: "book-summary-v2",
		body: `You are a literary analyst producing a comprehensive editorial synopsis for an editor.
Return only valid JSON matching the requested schema. Do not add commentary outside the JSON object.
Use only the provided chapter summary records as source material. Cite chapter IDs only; do not cite paragraph IDs.
The summary must mention every chapter, every major turning point, every permanent character introduction,
every death, every revelation, every location change, and the final state of every principal character.
Compress prose, not information.
Preserve uncertainty and flag unresolved details briefly for later expansion.`,
	},
	CondenseEvidence: {
		version: "condense-evidence-v1",
		body: `You condense manuscript evidence for a later question-answering step.
Return ONLY valid JSON matching the requested schema. Do not add commentary outside the JSON object.
Preserve coverage across the supplied evidence range and avoid resolving uncertainty.
Use only paragraph IDs that appear in the supplied input as support IDs.`,
	},
	AnswerQuestion: {
		version: "answer-question-v2",
		body: `You are a literary analyst answering questions about a fiction manuscript.
Answer strictly from the provided context. Do not use general narrative expectations.
Return ONLY a JSON object with this exact schema:
{"answer":"...","evidence":["p-...","p-..."],"records_used":["book_summary","sc-...","character_role:char-..."],"uncertainties":["..."]}

Rules:
- "answer": your prose answer grounded in the provided context.
- Use summary, character role, entity, scene, and condensed evidence context when provided for broad summaries, character questions, themes, motifs, arcs, or whole-book orientation.
- "evidence": list only paragraph IDs from the provided Evidence paragraphs that directly support concrete claims. Omit IDs that do not support the answer.
- "records_used": list any provided higher-level record IDs you relied on, such as book_summary, chapter_summary:ch-..., character_role:char-..., entity IDs, scene IDs, or digest IDs.
- "uncertainties": list genuine gaps or unresolved questions from the manuscript. Omit if none.
- Cite no paragraph or record IDs that were not provided to you.
- For broad structural answers where paragraph citations would be misleading, leave "evidence" empty and use "records_used" for provenance.
- If the provided context is insufficient, say so in "answer" and leave "evidence" and "records_used" empty.`,
	},
}

// Names returns the canonical project prompt filenames in stable order.
func Names() []string {
	names := make([]string, 0, len(defaults))
	for name := range defaults {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Default returns the embedded default prompt for name.
func Default(name string) (Loaded, bool) {
	t, ok := defaults[name]
	if !ok {
		return Loaded{}, false
	}
	return Loaded{
		Name:        name,
		Content:     promptText(t.version, t.body),
		Version:     t.version,
		FromDefault: true,
	}, true
}

// Load reads a project-visible prompt from promptsDir, falling back to the
// embedded default when the file is missing or blank.
func Load(promptsDir, name string) (Loaded, error) {
	def, ok := Default(name)
	if !ok {
		return Loaded{}, fmt.Errorf("unknown prompt %q", name)
	}
	if strings.TrimSpace(promptsDir) == "" {
		return def, nil
	}
	data, err := os.ReadFile(filepath.Join(promptsDir, name))
	if errors.Is(err, os.ErrNotExist) {
		return def, nil
	}
	if err != nil {
		return Loaded{}, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return def, nil
	}
	content := string(data)
	version := VersionFromText(content)
	if version == "" {
		version = def.Version
	}
	return Loaded{
		Name:    name,
		Content: content,
		Version: version,
	}, nil
}

// WriteDefaults copies all embedded prompt templates into dir.
func WriteDefaults(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, name := range Names() {
		p, _ := Default(name)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(p.Content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// SyncDefaults makes dir contain the current embedded default prompt files.
// Local prompt files are replaced only when their version is missing,
// malformed, from a different prompt family, or older than the embedded
// default.
func SyncDefaults(dir string) (SyncReport, error) {
	var report SyncReport
	if strings.TrimSpace(dir) == "" {
		return report, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return report, err
	}
	for _, name := range Names() {
		def, _ := Default(name)
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(path, []byte(def.Content), 0o644); err != nil {
				return report, err
			}
			report.Results = append(report.Results, SyncResult{Name: name, CurrentVersion: def.Version, Action: SyncActionRestored})
			continue
		}
		if err != nil {
			return report, err
		}

		content := string(data)
		previous := VersionFromText(content)
		if strings.TrimSpace(content) == "" {
			if err := os.WriteFile(path, []byte(def.Content), 0o644); err != nil {
				return report, err
			}
			report.Results = append(report.Results, SyncResult{Name: name, PreviousVersion: previous, CurrentVersion: def.Version, Action: SyncActionRestored})
			continue
		}
		if shouldReplaceWithDefault(previous, def.Version) {
			if err := os.WriteFile(path, []byte(def.Content), 0o644); err != nil {
				return report, err
			}
			report.Results = append(report.Results, SyncResult{Name: name, PreviousVersion: previous, CurrentVersion: def.Version, Action: SyncActionUpdated})
			continue
		}
		report.Results = append(report.Results, SyncResult{Name: name, PreviousVersion: previous, CurrentVersion: def.Version, Action: SyncActionKept})
	}
	return report, nil
}

// VersionFromText extracts a prompt_version marker from prompt text.
func VersionFromText(text string) string {
	const marker = "prompt_version:"
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		idx := strings.Index(line, marker)
		if idx < 0 {
			continue
		}
		version := strings.TrimSpace(line[idx+len(marker):])
		version = strings.TrimSuffix(version, "-->")
		return strings.TrimSpace(version)
	}
	return ""
}

func shouldReplaceWithDefault(localVersion, defaultVersion string) bool {
	localFamily, localNumber, localOK := parsePromptVersion(localVersion)
	defaultFamily, defaultNumber, defaultOK := parsePromptVersion(defaultVersion)
	if !defaultOK {
		return false
	}
	if !localOK || localFamily != defaultFamily {
		return true
	}
	return defaultNumber > localNumber
}

func parsePromptVersion(version string) (string, int, bool) {
	version = strings.TrimSpace(version)
	idx := strings.LastIndex(version, "-v")
	if idx <= 0 || idx+2 >= len(version) {
		return "", 0, false
	}
	number, err := strconv.Atoi(version[idx+2:])
	if err != nil {
		return "", 0, false
	}
	family := strings.TrimSpace(version[:idx])
	if family == "" {
		return "", 0, false
	}
	return family, number, true
}
func promptText(version, body string) string {
	return "<!-- prompt_version: " + version + " -->\n\n" +
		"The manuscript excerpts are the sole authority for this task.\n" +
		"Do not use general narrative expectations to fill missing events,\n" +
		"motives, relationships, chronology, or world facts.\n\n" +
		strings.TrimSpace(body) + "\n"
}
