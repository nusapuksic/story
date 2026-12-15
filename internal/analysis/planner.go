package analysis

import (
	"errors"
	"fmt"
	"strings"
)

var errPlanScopeUnavailable = errors.New("analysis chapter scope is unavailable")

// Request describes author-selected work. ExpandScope is explicit permission
// to include the complete book when a chapter-local request needs it.
type Request struct {
	Goals         []string `json:"goals"`
	ChapterID     string   `json:"chapter_id"`
	ExpandScope   bool     `json:"expand_scope"`
	Force         bool     `json:"force"`
	AuthorContext bool     `json:"author_context"`
}

// Work identifies one logical output and the exact prerequisite output keys.
// IDs are logical planning keys, never agent-assigned persistent record IDs.
type Work struct {
	Kind         string   `json:"kind"`
	ChapterID    string   `json:"chapter_id"`
	LogicalKey   string   `json:"logical_key"`
	Dependencies []string `json:"dependencies"`
}

type Expansion struct {
	Reason              string   `json:"reason"`
	RequestedChapterIDs []string `json:"requested_chapter_ids"`
	RequiredChapterIDs  []string `json:"required_chapter_ids"`
}

// Closure is a provider-free scope/dependency plan. Reuse and freshness are
// added by the application service after this pure registry computation.
type Closure struct {
	Goals                  []string   `json:"goals"`
	RequestedChapterScope  []string   `json:"requested_chapter_scope"`
	SearchedChapterScope   []string   `json:"searched_chapter_scope"`
	RequiredScopeExpansion *Expansion `json:"required_scope_expansion"`
	Tasks                  []Work     `json:"tasks"`
}

// BuildClosure returns the minimal prerequisite closure in topological order.
// chapterIDs must be the durable manuscript order; a chapter-local goal never
// acquires work from another chapter. No filesystem or database is consulted.
func BuildClosure(request Request, chapterIDs []string) (Closure, error) {
	if len(chapterIDs) == 0 {
		return Closure{}, fmt.Errorf("%w: no manuscript chapters found; import or synchronize a manuscript before planning analysis", errPlanScopeUnavailable)
	}
	knownChapters := make(map[string]bool, len(chapterIDs))
	for _, id := range chapterIDs {
		if strings.TrimSpace(id) == "" || strings.TrimSpace(id) != id {
			return Closure{}, fmt.Errorf("invalid manuscript chapter ID %q", id)
		}
		if knownChapters[id] {
			return Closure{}, fmt.Errorf("duplicate manuscript chapter ID %q", id)
		}
		knownChapters[id] = true
	}
	if request.ChapterID != "" && !knownChapters[request.ChapterID] {
		return Closure{}, fmt.Errorf("%w: unknown chapter %q; select a chapter in the current manuscript", errPlanScopeUnavailable, request.ChapterID)
	}
	selected := make(map[string]bool, len(request.Goals))
	for _, kind := range request.Goals {
		if _, ok := definition(kind); !ok {
			return Closure{}, fmt.Errorf("unknown goal %q; choose one of: %s", kind, strings.Join(Goals(), ", "))
		}
		selected[kind] = true
	}
	if len(selected) == 0 {
		return Closure{}, errors.New("select at least one analysis goal before building a closure")
	}
	requestedChapters := append([]string(nil), chapterIDs...)
	if request.ChapterID != "" {
		requestedChapters = []string{request.ChapterID}
	}
	result := Closure{Goals: []string{}, RequestedChapterScope: append([]string(nil), requestedChapters...), SearchedChapterScope: append([]string(nil), requestedChapters...), Tasks: []Work{}}
	needsBookScope := false
	for _, goal := range goalRegistry {
		if selected[goal.kind] {
			result.Goals = append(result.Goals, goal.kind)
			if goal.global {
				needsBookScope = true
			}
		}
	}
	if needsBookScope && request.ChapterID != "" && len(chapterIDs) > 1 {
		if !request.ExpandScope {
			result.RequiredScopeExpansion = &Expansion{Reason: "book-summary requires chapter summaries for the complete manuscript; authorize whole-book scope with --expand-scope", RequestedChapterIDs: append([]string(nil), requestedChapters...), RequiredChapterIDs: append([]string(nil), chapterIDs...)}
			return result, nil
		}
		result.SearchedChapterScope = append([]string(nil), chapterIDs...)
	}
	seen := map[string]bool{}
	var visit func(string, string)
	visit = func(kind, chapterID string) {
		goal, _ := definition(kind)
		key := logicalKey(kind, chapterID)
		if seen[key] {
			return
		}
		dependencies := []string{}
		for _, dependency := range goal.dependencies {
			if goal.global {
				for _, id := range chapterIDs {
					visit(dependency, id)
					dependencies = append(dependencies, logicalKey(dependency, id))
				}
			} else {
				visit(dependency, chapterID)
				dependencies = append(dependencies, logicalKey(dependency, chapterID))
			}
		}
		seen[key] = true
		result.Tasks = append(result.Tasks, Work{Kind: kind, ChapterID: chapterID, LogicalKey: key, Dependencies: dependencies})
	}
	for _, kind := range result.Goals {
		goal, _ := definition(kind)
		if goal.global {
			visit(kind, "")
		} else {
			for _, id := range requestedChapters {
				visit(kind, id)
			}
		}
	}
	return result, nil
}

func logicalKey(kind, chapterID string) string {
	if chapterID == "" {
		return kind + ":book"
	}
	return kind + ":" + chapterID
}
