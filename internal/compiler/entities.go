package compiler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nusapuksic/story/internal/decision"
	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/project"
	storyprompts "github.com/nusapuksic/story/internal/prompts"
	"github.com/nusapuksic/story/internal/provider"
	"github.com/nusapuksic/story/internal/store"
)

var entityResolutionTermTypes = []string{
	store.ReverseTermEntity,
	store.ReverseTermParticipant,
	store.ReverseTermPOV,
	store.ReverseTermLocation,
}

// EntityRecord represents one consolidated entity in model/entities.jsonl.
type EntityRecord struct {
	RecordType    string             `json:"record_type"`
	ID            string             `json:"id"`
	ChapterID     string             `json:"chapter_id"`
	Type          string             `json:"type"`
	CanonicalName string             `json:"canonical_name"`
	Aliases       []string           `json:"aliases,omitempty"`
	Evidence      []string           `json:"evidence"`
	Occurrences   []EntityOccurrence `json:"occurrences,omitempty"`
	Flags         []EntityFlag       `json:"flags,omitempty"`
	Generation    EntityGeneration   `json:"generation"`
	Status        string             `json:"status"`
}

// EntityOccurrence is the scene-scoped occurrence shape embedded in entity records.
type EntityOccurrence struct {
	ChapterID    string       `json:"chapter_id"`
	SceneID      string       `json:"scene_id"`
	SurfaceTexts []string     `json:"surface_texts"`
	SourceFields []string     `json:"source_fields"`
	Confidence   float64      `json:"confidence"`
	Flags        []EntityFlag `json:"flags,omitempty"`
}

// OccurrenceRecord is one scene-scoped entity occurrence in model/occurrences.jsonl.
type OccurrenceRecord struct {
	RecordType   string           `json:"record_type"`
	EntityID     string           `json:"entity_id"`
	ChapterID    string           `json:"chapter_id"`
	SceneID      string           `json:"scene_id"`
	SurfaceTexts []string         `json:"surface_texts"`
	SourceFields []string         `json:"source_fields"`
	Confidence   float64          `json:"confidence"`
	Flags        []EntityFlag     `json:"flags,omitempty"`
	Generation   EntityGeneration `json:"generation"`
	Status       string           `json:"status"`
}

// EntityFlag marks review-worthy consolidation decisions, such as likely typos.
type EntityFlag struct {
	Type       string  `json:"type"`
	Value      string  `json:"value,omitempty"`
	Suggested  string  `json:"suggested,omitempty"`
	Reason     string  `json:"reason,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
}

// EntityGeneration is provenance for generated entity records.
type EntityGeneration struct {
	RunID         string `json:"run_id"`
	Model         string `json:"model"`
	PromptVersion string `json:"prompt_version"`
	GeneratedAt   string `json:"generated_at"`
}

// EntitySnapshotRecord marks that all entity and occurrence records for a
// chapter have been fully written to model/entities.jsonl and
// model/occurrences.jsonl.
type EntitySnapshotRecord struct {
	RecordType      string `json:"record_type"` // "entity_snapshot"
	ChapterID       string `json:"chapter_id"`
	EntityCount     int    `json:"entity_count"`
	OccurrenceCount int    `json:"occurrence_count"`
	CommittedAt     string `json:"committed_at"` // RFC3339
}

type rawEntityResponse struct {
	Entities []rawEntityCandidate `json:"entities"`
}

type rawEntityCandidate struct {
	CanonicalName flexibleString     `json:"canonical_name"`
	Type          flexibleString     `json:"type"`
	Aliases       flexibleStringList `json:"aliases"`
	Occurrences   []rawOccurrence    `json:"occurrences"`
	Flags         []rawEntityFlag    `json:"flags"`
}

type rawOccurrence struct {
	SceneID      flexibleString     `json:"scene_id"`
	SurfaceTexts flexibleStringList `json:"surface_texts"`
	SurfaceText  flexibleString     `json:"surface_text"`
	Confidence   float64            `json:"confidence"`
	Flags        []rawEntityFlag    `json:"flags"`
}

type rawEntityFlag struct {
	Type       flexibleString `json:"type"`
	Value      flexibleString `json:"value"`
	Suggested  flexibleString `json:"suggested"`
	Reason     flexibleString `json:"reason"`
	Confidence float64        `json:"confidence"`
}

// compileEntities runs scene-card reverse-index consolidation for requested chapters.
func compileEntities(
	ctx context.Context,
	p *project.Project,
	st *store.Store,
	chapters []store.ChapterRow,
	opts Options,
	cfg sceneDetectConfig,
	run *Run,
) (int, error) {
	staging, err := optionalRunStagingStore(run)
	if err != nil {
		return 0, err
	}
	// Stage every decision result before creating either canonical artifact.
	// The files are opened by the first ordered commit callback.
	var entitiesFile, occurrencesFile *os.File
	defer func() {
		if entitiesFile != nil {
			_ = entitiesFile.Close()
		}
		if occurrencesFile != nil {
			_ = occurrencesFile.Close()
		}
	}()
	committer := compileArtifactCommitter{st: st, staging: staging}

	items := make([]OrderedWorkItem[entityWorkInput], 0, len(chapters))
	for chapterIndex, ch := range chapters {
		if !opts.Force {
			committed, err := st.IsEntitySnapshotCommitted(ch.ID)
			if err != nil {
				return 0, err
			}
			if committed {
				reportProgress(opts, ProgressEvent{Layer: LayerEntities, Stage: "item-skip", ChapterID: ch.ID, Current: chapterIndex + 1, Total: len(chapters), Message: fmt.Sprintf("Entities %s (%d/%d): already current", ch.ID, chapterIndex+1, len(chapters))})
				continue
			}
		}

		refs, err := st.ReverseIndexRefsForChapter(ch.ID, entityResolutionTermTypes)
		if err != nil {
			return 0, err
		}
		refs = filterNarratorPOVRefs(refs)
		items = append(items, OrderedWorkItem[entityWorkInput]{
			Sequence: len(items),
			TaskID:   ch.ID,
			Input: entityWorkInput{
				Chapter:      ch,
				ChapterIndex: chapterIndex,
				ChapterTotal: len(chapters),
				Refs:         refs,
				Force:        opts.Force,
			},
		})
	}

	total := 0
	err = RunOrderedWork(ctx, items, OrderedExecutorOptions{WorkerLimit: 1, StageAll: opts.DecisionClient != nil}, func(ctx context.Context, item OrderedWorkItem[entityWorkInput]) (entityWorkOutput, error) {
		input := item.Input
		output := entityWorkOutput{Input: input}
		if len(input.Refs) == 0 {
			reportProgress(opts, ProgressEvent{Layer: LayerEntities, Stage: "item-start", ChapterID: input.Chapter.ID, Current: input.ChapterIndex + 1, Total: input.ChapterTotal, Message: fmt.Sprintf("Entities %s (%d/%d): no reverse-index candidates", input.Chapter.ID, input.ChapterIndex+1, input.ChapterTotal)})
		} else {
			reportProgress(opts, ProgressEvent{Layer: LayerEntities, Stage: "item-start", ChapterID: input.Chapter.ID, Current: input.ChapterIndex + 1, Total: input.ChapterTotal, Message: fmt.Sprintf("Entities %s (%d/%d): consolidating %d reverse-index candidate(s)", input.Chapter.ID, input.ChapterIndex+1, input.ChapterTotal, len(input.Refs))})
		}
		if len(input.Refs) > 0 {
			var candidates []entityRecordCandidate
			var err error
			if opts.DecisionClient != nil {
				candidates, err = decideEntitiesForChapter(ctx, p, input.Chapter, input.Refs, opts.DecisionClient, opts.DecisionModel, opts.ExtractionProvider, opts.ExtractionModel, run)
			} else {
				candidates, err = consolidateEntitiesForChapter(ctx, p, input.Chapter, input.Refs,
					opts.ExtractionProvider, opts.ExtractionModel, cfg, run)
			}
			if err != nil {
				return entityWorkOutput{}, err
			}
			output.Candidates = candidates
		}
		if staging != nil {
			ref, err := stageEntityWorkResult(staging, item.Sequence, output)
			if err != nil {
				return entityWorkOutput{}, err
			}
			output.Staged = ref
		}
		return output, nil
	}, func(ctx context.Context, result OrderedWorkResult[entityWorkOutput]) error {
		if entitiesFile == nil {
			var err error
			entitiesFile, err = openAppendJSONL(p.Path(filepath.Join(project.ModelDir, "entities.jsonl")))
			if err != nil {
				return err
			}
			occurrencesFile, err = openAppendJSONL(p.Path(filepath.Join(project.ModelDir, "occurrences.jsonl")))
			if err != nil {
				return err
			}
			committer.entitiesFile, committer.occurrencesFile = entitiesFile, occurrencesFile
		}
		output := result.Output
		input := output.Input
		entities, occurrences := finalizeEntityCandidates(input.Chapter.ID, output.Candidates)
		output.Snapshot = entitySnapshotForRecords(input.Chapter.ID, entities, occurrences)
		if err := committer.CommitEntities(output, entities, occurrences); err != nil {
			return err
		}
		total += len(entities)
		reportProgress(opts, ProgressEvent{Layer: LayerEntities, Stage: "item-complete", ChapterID: input.Chapter.ID, Current: input.ChapterIndex + 1, Total: input.ChapterTotal, Message: fmt.Sprintf("Entities %s (%d/%d): completed (%d entities, %d occurrences)", input.Chapter.ID, input.ChapterIndex+1, input.ChapterTotal, len(entities), len(occurrences))})
		return nil
	})
	if err != nil {
		return total, err
	}
	return total, nil
}

const entityDecisionTemplateVersion = "entity-pairs-v1"

type endorsedEntityPair struct {
	a, b        int
	typo        bool
	probability float64
}

// decideEntitiesForChapter derives candidate surfaces from the reverse index.
// Laya can endorse a relationship, but cannot introduce a surface or scene ID.
func decideEntitiesForChapter(ctx context.Context, p *project.Project, ch store.ChapterRow, refs []store.ReverseIndexRef, client decision.Decider, model string, prov provider.Provider, textModel string, run *Run) ([]entityRecordCandidate, error) {
	type surface struct {
		name string
		typ  string
		refs []store.ReverseIndexRef
	}
	byKey := map[string]*surface{}
	for _, ref := range refs {
		name := strings.TrimSpace(ref.RawValue)
		if name == "" {
			name = strings.TrimSpace(ref.Term)
		}
		if name == "" || strings.TrimSpace(ref.SceneID) == "" {
			continue
		}
		key := normalizeEntitySurface(name)
		item := byKey[key]
		if item == nil {
			item = &surface{name: name, typ: entityTypeForRef(ref)}
			byKey[key] = item
		}
		item.refs = append(item.refs, ref)
		if item.typ == "unknown" {
			item.typ = entityTypeForRef(ref)
		}
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return nil, nil
	}
	answeringModel := ""
	unknown := make([]string, 0)
	for _, key := range keys {
		if byKey[key].typ == "unknown" {
			unknown = append(unknown, key)
		}
	}
	for start := 0; start < len(unknown); start += 2 {
		end := start + 2
		if end > len(unknown) {
			end = len(unknown)
		}
		batch := unknown[start:end]
		state := make([]map[string]any, 0, len(batch))
		questions := map[string]decision.Question{}
		for n, key := range batch {
			item := byKey[key]
			fields := make([]string, 0, len(item.refs))
			for _, ref := range item.refs {
				fields = append(fields, ref.SourceField)
			}
			state = append(state, map[string]any{"item": n, "name": item.name, "source_fields": dedupeStrings(fields), "scene_count": len(entityRefSceneIDs(item.refs))})
			questions[fmt.Sprintf("type_%d", n)] = decision.Question{Type: "choice", Instructions: fmt.Sprintf("What kind of story entity is item %d?", n), Criteria: map[string]string{"character": "person or named character", "location": "place", "organization": "institution or group", "object": "physical object or document", "event-concept": "event or abstract concept", "unknown": "insufficient context"}}
		}
		taskID := ids.NewTaskID()
		req := decision.Request{Model: model, State: state, Questions: questions}
		resp, timing, err := decideWithAudit(ctx, run, taskID, client, req)
		status, msg := TaskStatusCompleted, ""
		if err != nil {
			status, msg = TaskStatusFailed, err.Error()
		}
		recordEntityTask(run, taskID, ch.ID, status, entityDecisionTemplateVersion, msg, timing)
		if errors.Is(err, decision.ErrStateTruncated) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("entity type decision for %s: %w", ch.ID, err)
		}
		if p != nil && prov != nil {
			ambiguous := false
			for n := range batch {
				a := resp.Answers[fmt.Sprintf("type_%d", n)]
				if a.Probabilities[a.Choice] < .8 {
					ambiguous = true
					break
				}
			}
			if ambiguous {
				resp = clarifyDecision(ctx, p, run, taskID, client, req, resp, prov, textModel)
			}
		}
		answeringModel, err = consistentDecisionModel(answeringModel, resp.Model)
		if err != nil {
			return nil, fmt.Errorf("entity type decision for %s: %w", ch.ID, err)
		}
		for n, key := range batch {
			a := resp.Answers[fmt.Sprintf("type_%d", n)]
			if a.Probabilities[a.Choice] >= .8 {
				byKey[key].typ = normalizeEntityType(a.Choice)
			}
		}
	}
	parent := make([]int, len(keys))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			i = parent[i]
		}
		return i
	}
	type pair struct{ a, b int }
	pairs := make([]pair, 0)
	for i := range keys {
		for j := i + 1; j < len(keys); j++ {
			if byKey[keys[i]].typ != byKey[keys[j]].typ && byKey[keys[i]].typ != "unknown" && byKey[keys[j]].typ != "unknown" {
				continue
			}
			if likelyNamePair(keys[i], keys[j]) {
				pairs = append(pairs, pair{i, j})
			}
		}
	}
	endorsedPairs := make([]endorsedEntityPair, 0)
	for start := 0; start < len(pairs); start += 2 {
		end := start + 2
		if end > len(pairs) {
			end = len(pairs)
		}
		batch := pairs[start:end]
		state := make([]map[string]any, 0, len(batch))
		questions := map[string]decision.Question{}
		for n, item := range batch {
			a, b := byKey[keys[item.a]], byKey[keys[item.b]]
			state = append(state, map[string]any{"pair": n, "a": a.name, "b": b.name, "a_scenes": entityRefSceneIDs(a.refs), "b_scenes": entityRefSceneIDs(b.refs)})
			questions[fmt.Sprintf("same_%d", n)] = decision.Question{Type: "choice", Instructions: fmt.Sprintf("Do names in pair %d refer to the same %s?", n, a.typ), Criteria: map[string]string{"same": "same referent", "different": "different referents", "uncertain": "insufficient evidence"}}
			questions[fmt.Sprintf("typo_%d", n)] = decision.Question{Type: "choice", Instructions: fmt.Sprintf("Is one spelling in pair %d likely a typo of the other?", n), Criteria: map[string]string{"typo": "likely typographic error", "variant": "legitimate variant", "uncertain": "insufficient evidence"}}
		}
		taskID := ids.NewTaskID()
		req := decision.Request{Model: model, State: state, Questions: questions}
		resp, timing, err := decideWithAudit(ctx, run, taskID, client, req)
		status, message := TaskStatusCompleted, ""
		if err != nil {
			status, message = TaskStatusFailed, err.Error()
		}
		recordEntityTask(run, taskID, ch.ID, status, entityDecisionTemplateVersion, message, timing)
		if errors.Is(err, decision.ErrStateTruncated) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("entity decision for %s: %w", ch.ID, err)
		}
		if p != nil && prov != nil {
			ambiguous := false
			for n := range batch {
				a := resp.Answers[fmt.Sprintf("same_%d", n)]
				if a.Probabilities[a.Choice] < .95 {
					ambiguous = true
					break
				}
			}
			if ambiguous {
				resp = clarifyDecision(ctx, p, run, taskID, client, req, resp, prov, textModel)
			}
		}
		answeringModel, err = consistentDecisionModel(answeringModel, resp.Model)
		if err != nil {
			return nil, fmt.Errorf("entity pair decision for %s: %w", ch.ID, err)
		}
		for n, item := range batch {
			same := resp.Answers[fmt.Sprintf("same_%d", n)]
			typo := resp.Answers[fmt.Sprintf("typo_%d", n)]
			if same.Choice == "same" && same.Probabilities["same"] >= 0.95 {
				endorsedPairs = append(endorsedPairs, endorsedEntityPair{item.a, item.b, typo.Choice == "typo" && typo.Probabilities["typo"] >= 0.95, same.Probabilities["same"]})
			}
		}
	}
	// Require every cross-group relationship to be directly endorsed. A chain
	// of similar spellings cannot turn an unjudged or uncertain pair into a merge.
	for _, item := range endorsedPairs {
		ra, rb := find(item.a), find(item.b)
		if ra == rb {
			continue
		}
		conflict := false
		for i := range keys {
			if find(i) != ra {
				continue
			}
			for j := range keys {
				if find(j) != rb {
					continue
				}
				a, b := i, j
				if a > b {
					a, b = b, a
				}
				if !isEndorsedEntityPair(a, b, endorsedPairs) {
					conflict = true
					break
				}
			}
			if conflict {
				break
			}
		}
		if !conflict {
			parent[rb] = ra
		}
	}
	groups := map[int][]int{}
	for i := range keys {
		groups[find(i)] = append(groups[find(i)], i)
	}
	groupRoots := make([]int, 0, len(groups))
	for root := range groups {
		groupRoots = append(groupRoots, root)
	}
	sort.Ints(groupRoots)
	generation := EntityGeneration{RunID: runID(run), Model: answeringModel, PromptVersion: entityDecisionTemplateVersion, GeneratedAt: time.Now().UTC().Format(time.RFC3339)}
	out := make([]entityRecordCandidate, 0, len(groups))
	for _, root := range groupRoots {
		members := groups[root]
		canonical := byKey[keys[members[0]]]
		candidate := entityRecordCandidate{Type: canonical.typ, CanonicalName: canonical.name, Generation: generation, Status: "generated"}
		byScene := map[string]*occurrenceRecordCandidate{}
		for _, index := range members {
			item := byKey[keys[index]]
			if candidate.Type == "unknown" && item.typ != "unknown" {
				candidate.Type = item.typ
			}
			if index != members[0] {
				candidate.Aliases = append(candidate.Aliases, item.name)
			}
			for _, ref := range item.refs {
				occ := byScene[ref.SceneID]
				if occ == nil {
					occ = &occurrenceRecordCandidate{ChapterID: ch.ID, SceneID: ref.SceneID, Confidence: 1, Generation: generation, Status: "generated"}
					byScene[ref.SceneID] = occ
				}
				name := strings.TrimSpace(ref.RawValue)
				if name == "" {
					name = strings.TrimSpace(ref.Term)
				}
				occ.SurfaceTexts = append(occ.SurfaceTexts, name)
				field := strings.TrimSpace(ref.SourceField)
				if field == "" {
					field = strings.TrimSpace(ref.TermType)
				}
				occ.SourceFields = append(occ.SourceFields, field)
			}
		}
		for _, endorsed := range endorsedPairs {
			if !endorsed.typo || find(endorsed.a) != root || find(endorsed.b) != root {
				continue
			}
			candidate.Flags = append(candidate.Flags, EntityFlag{Type: "possible_typo", Value: byKey[keys[endorsed.b]].name, Suggested: byKey[keys[endorsed.a]].name, Confidence: endorsed.probability})
		}
		sceneIDs := make([]string, 0, len(byScene))
		for sid := range byScene {
			sceneIDs = append(sceneIDs, sid)
		}
		sort.Strings(sceneIDs)
		for _, sid := range sceneIDs {
			occ := *byScene[sid]
			occ.SurfaceTexts = dedupeStrings(occ.SurfaceTexts)
			occ.SourceFields = dedupeStrings(occ.SourceFields)
			candidate.Occurrences = append(candidate.Occurrences, occ)
			candidate.Evidence = append(candidate.Evidence, sid)
		}
		out = append(out, candidate)
	}
	return out, nil
}

func entityTypeForRef(ref store.ReverseIndexRef) string {
	switch strings.ToLower(strings.TrimSpace(ref.TermType)) {
	case store.ReverseTermParticipant:
		return "character"
	case store.ReverseTermPOV:
		if isNarratorPOVLabel(ref.RawValue) {
			return "unknown"
		}
		return "character"
	case store.ReverseTermLocation:
		return "location"
	default:
		return "unknown"
	}
}

// POV is freeform editorial metadata. Generic viewpoint labels only become
// entity candidates when the same surface also appears in a non-POV signal.
func filterNarratorPOVRefs(refs []store.ReverseIndexRef) []store.ReverseIndexRef {
	entitySurfaces := map[string]bool{}
	for _, ref := range refs {
		if strings.EqualFold(strings.TrimSpace(ref.TermType), store.ReverseTermPOV) {
			continue
		}
		entitySurfaces[normalizeEntitySurface(ref.RawValue)] = true
	}
	out := make([]store.ReverseIndexRef, 0, len(refs))
	for _, ref := range refs {
		if strings.EqualFold(strings.TrimSpace(ref.TermType), store.ReverseTermPOV) && isNarratorPOVLabel(ref.RawValue) && !entitySurfaces[normalizeEntitySurface(ref.RawValue)] {
			continue
		}
		out = append(out, ref)
	}
	return out
}

func isNarratorPOVLabel(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.NewReplacer("-", " ", "_", " ", ".", " ", "/", " ").Replace(value)
	value = strings.Join(strings.Fields(value), " ")
	switch value {
	case "unspecified", "unspecified narrator", "unspecified world narrator", "unknown", "none", "world narrator", "narrator", "omniscient", "omniscient narrator", "first person", "first person narrator", "second person", "second person narrator", "third person", "third person limited", "third person omniscient", "third person narrator", "external narrator", "objective narrator":
		return true
	default:
		return false
	}
}
func entityRefSceneIDs(refs []store.ReverseIndexRef) []string {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, ref.SceneID)
	}
	return sortedCleanStrings(ids)
}
func likelyNamePair(a, b string) bool {
	if a == b {
		return false
	}
	if strings.Contains(a, b) || strings.Contains(b, a) {
		return true
	}
	if len([]rune(a)) > 64 || len([]rune(b)) > 64 {
		return false
	}
	return nameEditDistanceAtMostTwo([]rune(a), []rune(b))
}
func nameEditDistanceAtMostTwo(a, b []rune) bool {
	if len(a)-len(b) > 2 || len(b)-len(a) > 2 {
		return false
	}
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		min := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = prev[j] + 1
			if cur[j-1]+1 < cur[j] {
				cur[j] = cur[j-1] + 1
			}
			if prev[j-1]+cost < cur[j] {
				cur[j] = prev[j-1] + cost
			}
			if cur[j] < min {
				min = cur[j]
			}
		}
		if min > 2 {
			return false
		}
		prev = cur
	}
	return prev[len(b)] <= 2
}
func isEndorsedEntityPair(a, b int, pairs []endorsedEntityPair) bool {
	for _, pair := range pairs {
		if pair.a == a && pair.b == b {
			return true
		}
	}
	return false
}

func consistentDecisionModel(previous, actual string) (string, error) {
	actual = strings.TrimSpace(actual)
	if actual == "" {
		return "", fmt.Errorf("decision response did not identify the answering model")
	}
	if previous != "" && !strings.EqualFold(previous, actual) {
		return "", fmt.Errorf("decision batches used different answering models %q and %q", previous, actual)
	}
	return actual, nil
}

func stageEntityWorkResult(staging *RunStagingStore, sequence int, output entityWorkOutput) (StagedResultRef, error) {
	if staging == nil {
		return StagedResultRef{}, nil
	}
	return staging.StageJSON(LayerEntities, StagedResultMeta{
		Sequence:      sequence,
		TaskID:        output.Input.Chapter.ID,
		TargetID:      output.Input.Chapter.ID,
		SchemaVersion: 2,
	}, stagedEntityPayload{Candidates: output.Candidates})
}

func finalizeEntityCandidates(chapterID string, candidates []entityRecordCandidate) ([]EntityRecord, []OccurrenceRecord) {
	entities := make([]EntityRecord, 0, len(candidates))
	var occurrences []OccurrenceRecord
	for _, candidate := range candidates {
		if len(candidate.Occurrences) == 0 {
			continue
		}
		entityID := ids.NewEntityID()
		entityOccurrences := make([]EntityOccurrence, 0, len(candidate.Occurrences))
		for _, occurrenceCandidate := range candidate.Occurrences {
			occ := OccurrenceRecord{
				RecordType:   "occurrence",
				EntityID:     entityID,
				ChapterID:    occurrenceCandidate.ChapterID,
				SceneID:      occurrenceCandidate.SceneID,
				SurfaceTexts: occurrenceCandidate.SurfaceTexts,
				SourceFields: occurrenceCandidate.SourceFields,
				Confidence:   occurrenceCandidate.Confidence,
				Flags:        occurrenceCandidate.Flags,
				Generation:   occurrenceCandidate.Generation,
				Status:       occurrenceCandidate.Status,
			}
			occurrences = append(occurrences, occ)
			entityOccurrences = append(entityOccurrences, EntityOccurrence{
				ChapterID:    occ.ChapterID,
				SceneID:      occ.SceneID,
				SurfaceTexts: occ.SurfaceTexts,
				SourceFields: occ.SourceFields,
				Confidence:   occ.Confidence,
				Flags:        occ.Flags,
			})
		}
		entity := EntityRecord{
			RecordType:    "entity",
			ID:            entityID,
			ChapterID:     chapterID,
			Type:          candidate.Type,
			CanonicalName: candidate.CanonicalName,
			Aliases:       candidate.Aliases,
			Evidence:      candidate.Evidence,
			Occurrences:   entityOccurrences,
			Flags:         candidate.Flags,
			Generation:    candidate.Generation,
			Status:        candidate.Status,
		}
		entities = append(entities, entity)
	}
	return entities, occurrences
}

func entityRowFromRecord(entity EntityRecord) store.EntityRow {
	rawBytes, _ := json.Marshal(entity)
	return store.EntityRow{
		ID:              entity.ID,
		ChapterID:       entity.ChapterID,
		Type:            entity.Type,
		CanonicalName:   entity.CanonicalName,
		Aliases:         entity.Aliases,
		Evidence:        entity.Evidence,
		GenerationRun:   entity.Generation.RunID,
		GenerationModel: entity.Generation.Model,
		PromptVersion:   entity.Generation.PromptVersion,
		Status:          entity.Status,
		RawJSON:         string(rawBytes),
	}
}

func entitySnapshotForRecords(chapterID string, entities []EntityRecord, occurrences []OccurrenceRecord) EntitySnapshotRecord {
	return EntitySnapshotRecord{
		RecordType:      "entity_snapshot",
		ChapterID:       chapterID,
		EntityCount:     len(entities),
		OccurrenceCount: uniqueOccurrenceRecordCount(occurrences),
		CommittedAt:     time.Now().UTC().Format(time.RFC3339),
	}
}

func uniqueOccurrenceRecordCount(occurrences []OccurrenceRecord) int {
	seen := make(map[string]bool, len(occurrences))
	for _, occurrence := range occurrences {
		key := occurrence.EntityID + "\x00" + occurrence.SceneID
		seen[key] = true
	}
	return len(seen)
}

func occurrenceRowFromRecord(occurrence OccurrenceRecord) store.OccurrenceRow {
	rawBytes, _ := json.Marshal(occurrence)
	return store.OccurrenceRow{
		EntityID:        occurrence.EntityID,
		ChapterID:       occurrence.ChapterID,
		SceneID:         occurrence.SceneID,
		SurfaceTexts:    occurrence.SurfaceTexts,
		SourceFields:    occurrence.SourceFields,
		Confidence:      occurrence.Confidence,
		GenerationRun:   occurrence.Generation.RunID,
		GenerationModel: occurrence.Generation.Model,
		PromptVersion:   occurrence.Generation.PromptVersion,
		Status:          occurrence.Status,
		RawJSON:         string(rawBytes),
	}
}

func consolidateEntitiesForChapter(
	ctx context.Context,
	p *project.Project,
	ch store.ChapterRow,
	refs []store.ReverseIndexRef,
	prov provider.Provider,
	model string,
	cfg sceneDetectConfig,
	run *Run,
) ([]entityRecordCandidate, error) {
	if prov == nil {
		return nil, fmt.Errorf("no LLM provider: cannot consolidate entities for %s", ch.ID)
	}
	loadedPrompt := loadCompilerPrompt(p, storyprompts.EntityResolution)
	prompt := buildEntityPrompt(ch, refs)
	taskID := ids.NewTaskID()
	req := provider.GenerationRequest{
		Model: model,
		Messages: []provider.Message{
			{Role: "system", Content: loadedPrompt.Content},
			{Role: "user", Content: prompt},
		},
		Temperature: cfg.Temperature,
		MaxTokens:   cfg.MaxOutputTokens,
		JSONMode:    true,
	}
	resp, timing, err := generateWithAudit(ctx, run, taskID, prov, req)
	if err != nil {
		recordEntityTask(run, taskID, ch.ID, TaskStatusFailed, loadedPrompt.Version, err.Error(), timing)
		return nil, fmt.Errorf("entity consolidation LLM call for %s: %w", ch.ID, err)
	}

	candidates, parseErr := parseEntityResponse(resp.Content, ch.ID, refs, runID(run), model, loadedPrompt.Version)
	status := TaskStatusCompleted
	errMsg := ""
	if parseErr != nil {
		status = TaskStatusFailed
		errMsg = parseErr.Error()
	}
	recordEntityTask(run, taskID, ch.ID, status, loadedPrompt.Version, errMsg, timing)
	if parseErr != nil {
		return candidates, fmt.Errorf("entity consolidation output for %s: %w", ch.ID, parseErr)
	}
	return candidates, nil
}

func buildEntityPrompt(ch store.ChapterRow, refs []store.ReverseIndexRef) string {
	var sb strings.Builder
	sb.WriteString("Consolidate candidate entities from scene-card reverse-index results as JSON.\n")
	sb.WriteString("Chapter ID: ")
	sb.WriteString(ch.ID)
	sb.WriteString("\nTitle: ")
	sb.WriteString(ch.Title)
	sb.WriteString("\nReturn JSON matching the schema:\n")
	sb.WriteString(`{"entities":[{"canonical_name":"...","type":"character|location|object|organization|group|document|event-concept|unknown","aliases":[],"occurrences":[{"scene_id":"sc-...","surface_texts":["..."],"confidence":0.9,"flags":[{"type":"possible_typo","value":"...","suggested":"...","reason":"...","confidence":0.8}]}],"flags":[]}]}`)
	sb.WriteString("\nUse only scene IDs and surface_texts listed below. Occurrences are scene-scoped. ")
	sb.WriteString("For each occurrence, copy surface_texts exactly from that occurrence's own scene block; omit the occurrence if no listed surface applies. ")
	sb.WriteString("Merge aliases conservatively; preserve ambiguity by keeping uncertain names separate. ")
	sb.WriteString("Flag likely typos instead of silently correcting original surface_texts.\n\n")
	sb.WriteString("Reverse-index candidates:\n")
	writeReverseIndexRefs(&sb, refs)
	return sb.String()
}

func writeReverseIndexRefs(sb *strings.Builder, refs []store.ReverseIndexRef) {
	byScene := make(map[string]map[string][]string)
	var scenes []string
	seenScene := make(map[string]bool)
	for _, ref := range refs {
		if strings.TrimSpace(ref.SceneID) == "" || strings.TrimSpace(ref.RawValue) == "" {
			continue
		}
		if !seenScene[ref.SceneID] {
			seenScene[ref.SceneID] = true
			scenes = append(scenes, ref.SceneID)
		}
		field := strings.TrimSpace(ref.SourceField)
		if field == "" {
			field = strings.TrimSpace(ref.TermType)
		}
		if byScene[ref.SceneID] == nil {
			byScene[ref.SceneID] = make(map[string][]string)
		}
		byScene[ref.SceneID][field] = append(byScene[ref.SceneID][field], ref.RawValue)
	}
	for _, sceneID := range scenes {
		sb.WriteString("- scene ")
		sb.WriteString(sceneID)
		sb.WriteString("\n")
		fields := make([]string, 0, len(byScene[sceneID]))
		for field := range byScene[sceneID] {
			fields = append(fields, field)
		}
		sort.Strings(fields)
		for _, field := range fields {
			values := dedupeStrings(byScene[sceneID][field])
			if len(values) == 0 {
				continue
			}
			sb.WriteString("  ")
			sb.WriteString(field)
			sb.WriteString(": ")
			sb.WriteString(strings.Join(values, "; "))
			sb.WriteString("\n")
		}
	}
}

func parseEntityResponse(content, chapterID string, refs []store.ReverseIndexRef, runID, model, promptVersion string) ([]entityRecordCandidate, error) {
	content = stripJSONFences(content)
	var raw rawEntityResponse
	strictEvidence := true
	if err := json.Unmarshal([]byte(content), &raw); err != nil {
		if !isTruncatedJSONError(err) {
			return nil, fmt.Errorf("parse entity response for %s: %w", chapterID, err)
		}
		raw = salvageTruncatedEntityResponse(content)
		strictEvidence = false
	}
	return entityCandidatesFromRaw(raw, chapterID, refs, runID, model, promptVersion, strictEvidence)
}

func entityCandidatesFromRaw(
	raw rawEntityResponse,
	chapterID string,
	refs []store.ReverseIndexRef,
	runID, model, promptVersion string,
	strictEvidence bool,
) ([]entityRecordCandidate, error) {
	refIndex := newEntityRefIndex(refs)
	generation := EntityGeneration{
		RunID:         runID,
		Model:         model,
		PromptVersion: promptVersion,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	var candidates []entityRecordCandidate
	for _, cand := range raw.Entities {
		name := strings.TrimSpace(string(cand.CanonicalName))
		if name == "" {
			continue
		}
		aliases := dedupeStrings([]string(cand.Aliases))
		flags := entityFlagsFromRaw(cand.Flags)
		var occurrences []occurrenceRecordCandidate
		seenScenes := make(map[string]bool)
		for _, rawOccurrence := range cand.Occurrences {
			occ, ok, err := occurrenceCandidateFromRaw(rawOccurrence, chapterID, name, aliases, generation, refIndex, strictEvidence)
			if err != nil {
				return nil, err
			}
			if !ok || seenScenes[occ.SceneID] {
				continue
			}
			seenScenes[occ.SceneID] = true
			occurrences = append(occurrences, occ)
		}
		if len(occurrences) == 0 {
			continue
		}
		evidence := occurrenceSceneIDs(occurrences)
		candidates = append(candidates, entityRecordCandidate{
			Type:          normalizeEntityType(string(cand.Type)),
			CanonicalName: name,
			Aliases:       aliases,
			Evidence:      evidence,
			Occurrences:   occurrences,
			Flags:         flags,
			Generation:    generation,
			Status:        "generated",
		})
	}
	return candidates, nil
}

type entityRefIndex struct {
	refsByScene  map[string][]store.ReverseIndexRef
	termsByScene map[string]map[string][]store.ReverseIndexRef
}

func newEntityRefIndex(refs []store.ReverseIndexRef) entityRefIndex {
	idx := entityRefIndex{
		refsByScene:  make(map[string][]store.ReverseIndexRef),
		termsByScene: make(map[string]map[string][]store.ReverseIndexRef),
	}
	for _, ref := range refs {
		sceneID := strings.TrimSpace(ref.SceneID)
		term := strings.TrimSpace(ref.RawValue)
		if term == "" {
			term = strings.TrimSpace(ref.Term)
		}
		if sceneID == "" || term == "" {
			continue
		}
		ref.RawValue = term
		idx.refsByScene[sceneID] = append(idx.refsByScene[sceneID], ref)
		key := normalizeEntitySurface(term)
		if idx.termsByScene[sceneID] == nil {
			idx.termsByScene[sceneID] = make(map[string][]store.ReverseIndexRef)
		}
		idx.termsByScene[sceneID][key] = append(idx.termsByScene[sceneID][key], ref)
	}
	return idx
}

func occurrenceCandidateFromRaw(
	raw rawOccurrence,
	chapterID, canonicalName string,
	aliases []string,
	generation EntityGeneration,
	idx entityRefIndex,
	strictEvidence bool,
) (occurrenceRecordCandidate, bool, error) {
	sceneID := strings.TrimSpace(string(raw.SceneID))
	if sceneID == "" {
		return occurrenceRecordCandidate{}, false, nil
	}
	if len(idx.refsByScene[sceneID]) == 0 {
		if strictEvidence {
			return occurrenceRecordCandidate{}, false, fmt.Errorf("entity %q cites unknown scene ID %q", canonicalName, sceneID)
		}
		return occurrenceRecordCandidate{}, false, nil
	}

	surfaces := dedupeStrings([]string(raw.SurfaceTexts))
	if surface := strings.TrimSpace(string(raw.SurfaceText)); surface != "" {
		surfaces = dedupeStrings(append(surfaces, surface))
	}
	if len(surfaces) == 0 {
		surfaces = matchingSceneTerms(sceneID, append([]string{canonicalName}, aliases...), idx)
	}
	surfaces, sourceFields := filterOccurrenceSurfaces(sceneID, surfaces, idx)
	if len(surfaces) == 0 {
		return occurrenceRecordCandidate{}, false, nil
	}
	confidence := clampConfidence(raw.Confidence)
	if confidence == 0 {
		confidence = 0.8
	}
	return occurrenceRecordCandidate{
		ChapterID:    chapterID,
		SceneID:      sceneID,
		SurfaceTexts: surfaces,
		SourceFields: sourceFields,
		Confidence:   confidence,
		Flags:        entityFlagsFromRaw(raw.Flags),
		Generation:   generation,
		Status:       "generated",
	}, true, nil
}

func matchingSceneTerms(sceneID string, names []string, idx entityRefIndex) []string {
	var out []string
	for _, name := range names {
		key := normalizeEntitySurface(name)
		for _, ref := range idx.termsByScene[sceneID][key] {
			out = append(out, ref.RawValue)
		}
	}
	return dedupeStrings(out)
}

func filterOccurrenceSurfaces(sceneID string, surfaces []string, idx entityRefIndex) ([]string, []string) {
	var filtered []string
	var fields []string
	for _, surface := range surfaces {
		key := normalizeEntitySurface(surface)
		for _, ref := range idx.termsByScene[sceneID][key] {
			filtered = append(filtered, ref.RawValue)
			field := strings.TrimSpace(ref.SourceField)
			if field == "" {
				field = strings.TrimSpace(ref.TermType)
			}
			fields = append(fields, field)
		}
	}
	return dedupeStrings(filtered), dedupeStrings(fields)
}

func normalizeEntitySurface(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func occurrenceSceneIDs(occurrences []occurrenceRecordCandidate) []string {
	ids := make([]string, 0, len(occurrences))
	for _, occ := range occurrences {
		ids = append(ids, occ.SceneID)
	}
	ids = dedupeStrings(ids)
	sort.Strings(ids)
	return ids
}

func entityFlagsFromRaw(rawFlags []rawEntityFlag) []EntityFlag {
	flags := make([]EntityFlag, 0, len(rawFlags))
	for _, raw := range rawFlags {
		flag := EntityFlag{
			Type:       strings.TrimSpace(string(raw.Type)),
			Value:      strings.TrimSpace(string(raw.Value)),
			Suggested:  strings.TrimSpace(string(raw.Suggested)),
			Reason:     strings.TrimSpace(string(raw.Reason)),
			Confidence: clampConfidence(raw.Confidence),
		}
		if flag.Type == "" {
			continue
		}
		flags = append(flags, flag)
	}
	return flags
}

func clampConfidence(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

func salvageTruncatedEntityResponse(content string) rawEntityResponse {
	arrayStart, ok := entityArrayStart(content)
	if !ok {
		return rawEntityResponse{}
	}

	var out rawEntityResponse
	for _, snippet := range completeJSONObjectSnippets(content, arrayStart) {
		var cand rawEntityCandidate
		if err := json.Unmarshal([]byte(snippet), &cand); err == nil {
			out.Entities = append(out.Entities, cand)
		}
	}
	return out
}

func entityArrayStart(content string) (int, bool) {
	key := strings.Index(content, `"entities"`)
	if key < 0 {
		return -1, false
	}
	for i := key + len(`"entities"`); i < len(content); i++ {
		switch content[i] {
		case '[':
			return i, true
		case ':', ' ', '\n', '\r', '\t':
			continue
		default:
			return -1, false
		}
	}
	return -1, false
}

func completeJSONObjectSnippets(content string, arrayStart int) []string {
	var snippets []string
	inString := false
	escaped := false
	depth := 0
	objectStart := -1

	for i := arrayStart + 1; i < len(content); i++ {
		ch := content[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch ch {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}

		switch ch {
		case '"':
			inString = true
		case ']':
			if objectStart < 0 {
				return snippets
			}
			depth--
		case '{':
			if objectStart < 0 {
				objectStart = i
			}
			depth++
		case '[':
			if objectStart >= 0 {
				depth++
			}
		case '}':
			if objectStart >= 0 {
				depth--
				if depth == 0 {
					snippets = append(snippets, content[objectStart:i+1])
					objectStart = -1
				}
			}
		}
	}
	return snippets
}

func normalizeEntityType(value string) string {
	switch strings.TrimSpace(strings.ToLower(value)) {
	case "character", "location", "object", "organization", "group", "document", "event-concept", "unknown":
		return strings.TrimSpace(strings.ToLower(value))
	default:
		return "unknown"
	}
}

func recordEntityTask(run *Run, taskID, chapterID, status, promptVersion, errMsg string, timings ...taskTiming) {
	if run == nil {
		return
	}
	record := TaskRecord{
		TaskID:        taskID,
		RunID:         runID(run),
		TaskType:      "entity-resolution",
		ChapterID:     chapterID,
		PromptVersion: promptVersion,
		Status:        status,
		Error:         errMsg,
	}
	if len(timings) > 0 {
		timings[0].applyTo(&record)
	}
	_ = run.recordTask(record)
}
