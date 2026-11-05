package analysis_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/analysis"
)

var orderedChapters = []string{"ch-0001", "ch-0002", "ch-0003"}

func TestSceneAnalysisChapterCreatesNoUnrelatedWork(t *testing.T) {
	closure, err := analysis.BuildClosure(analysis.Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0003"}, orderedChapters)
	if err != nil {
		t.Fatal(err)
	}
	want := []analysis.Work{{Kind: "scene-analysis", ChapterID: "ch-0003", LogicalKey: "scene-analysis:ch-0003", Dependencies: []string{}}}
	if !reflect.DeepEqual(closure.Tasks, want) || !reflect.DeepEqual(closure.SearchedChapterScope, []string{"ch-0003"}) || closure.RequiredScopeExpansion != nil {
		t.Fatalf("chapter-local plan widened: %+v", closure)
	}
}

func TestBookSummaryRequiresExplicitWholeBookExpansion(t *testing.T) {
	request := analysis.Request{Goals: []string{"book-summary"}, ChapterID: "ch-0003"}
	blocked, err := analysis.BuildClosure(request, orderedChapters)
	if err != nil {
		t.Fatal(err)
	}
	if blocked.RequiredScopeExpansion == nil || len(blocked.Tasks) != 0 || !reflect.DeepEqual(blocked.SearchedChapterScope, []string{"ch-0003"}) {
		t.Fatalf("book scope silently expanded: %+v", blocked)
	}
	expansion := blocked.RequiredScopeExpansion
	if !reflect.DeepEqual(expansion.RequestedChapterIDs, []string{"ch-0003"}) || !reflect.DeepEqual(expansion.RequiredChapterIDs, orderedChapters) || !strings.Contains(expansion.Reason, "--expand-scope") {
		t.Fatalf("unactionable expansion: %+v", expansion)
	}
	request.ExpandScope = true
	approved, err := analysis.BuildClosure(request, orderedChapters)
	if err != nil {
		t.Fatal(err)
	}
	if approved.RequiredScopeExpansion != nil || len(approved.Tasks) != 7 || !reflect.DeepEqual(approved.RequestedChapterScope, []string{"ch-0003"}) || !reflect.DeepEqual(approved.SearchedChapterScope, orderedChapters) {
		t.Fatalf("approved closure: %+v", approved)
	}
	book := approved.Tasks[len(approved.Tasks)-1]
	if book.LogicalKey != "book-summary:book" || book.ChapterID != "" || !reflect.DeepEqual(book.Dependencies, []string{"chapter-summary:ch-0001", "chapter-summary:ch-0002", "chapter-summary:ch-0003"}) {
		t.Fatalf("book dependencies: %+v", book)
	}
	assertMinimalTopological(t, approved.Tasks)
	// A requested chapter already covers an entire one-chapter manuscript;
	// there is no additional scope for the author to authorize.
	one, err := analysis.BuildClosure(analysis.Request{Goals: []string{"book-summary"}, ChapterID: "ch-0001"}, orderedChapters[:1])
	if err != nil || one.RequiredScopeExpansion != nil || len(one.Tasks) != 3 || !reflect.DeepEqual(one.SearchedChapterScope, []string{"ch-0001"}) {
		t.Fatalf("single-chapter global request: %+v %v", one, err)
	}
	assertMinimalTopological(t, one.Tasks)
}

func TestAllChapterRequestStillRequiresExpansionAndKeepsOtherLocalGoalsScoped(t *testing.T) {
	request := analysis.Request{Goals: analysis.Goals(), ChapterID: "ch-0003"}
	blocked, err := analysis.BuildClosure(request, orderedChapters)
	if err != nil {
		t.Fatal(err)
	}
	if blocked.RequiredScopeExpansion == nil || len(blocked.Tasks) != 0 {
		t.Fatal("all bypassed chapter expansion")
	}
	request.ExpandScope = true
	closure, err := analysis.BuildClosure(request, orderedChapters)
	if err != nil {
		t.Fatal(err)
	}
	if len(closure.Tasks) != 10 {
		t.Fatalf("unnecessary local tasks added: %+v", closure.Tasks)
	}
	for _, work := range closure.Tasks {
		if (work.Kind == "character-map" || work.Kind == "role-analysis" || work.Kind == "semantic-review") && work.ChapterID != "ch-0003" {
			t.Fatalf("local goal widened beyond required book prerequisites: %+v", work)
		}
	}
	assertMinimalTopological(t, closure.Tasks)
}

func TestClosureDeduplicatesAndNormalizesGoalOrderWithoutMutatingInputs(t *testing.T) {
	goals := []string{"semantic-review", "chapter-summary", "role-analysis", "semantic-review"}
	chapters := []string{"ch-0003", "ch-0001", "ch-0002"}
	goalsBefore := append([]string(nil), goals...)
	chaptersBefore := append([]string(nil), chapters...)
	request := analysis.Request{Goals: goals, ChapterID: "ch-0003"}
	first, err := analysis.BuildClosure(request, chapters)
	if err != nil {
		t.Fatal(err)
	}
	second, err := analysis.BuildClosure(analysis.Request{Goals: []string{"role-analysis", "semantic-review", "chapter-summary"}, ChapterID: "ch-0003", Force: true, AuthorContext: true}, chapters)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) || len(first.Tasks) != 5 {
		t.Fatalf("nondeterministic or redundant closure: first=%+v second=%+v", first, second)
	}
	if !reflect.DeepEqual(goals, goalsBefore) || !reflect.DeepEqual(chapters, chaptersBefore) {
		t.Fatal("planner mutated inputs")
	}
	first.Goals[0] = "changed"
	first.RequestedChapterScope[0] = "changed"
	first.SearchedChapterScope[0] = "changed"
	if !reflect.DeepEqual(goals, goalsBefore) || !reflect.DeepEqual(chapters, chaptersBefore) || second.RequestedChapterScope[0] != "ch-0003" {
		t.Fatal("returned slices alias input or another plan")
	}
	assertMinimalTopological(t, second.Tasks)
}

func TestClosurePreservesManuscriptChapterOrderAndAllIsTopological(t *testing.T) {
	chapters := []string{"ch-0003", "ch-0001", "ch-0002"}
	closure, err := analysis.BuildClosure(analysis.Request{Goals: analysis.Goals()}, chapters)
	if err != nil {
		t.Fatal(err)
	}
	if len(closure.Tasks) != 16 || !reflect.DeepEqual(closure.SearchedChapterScope, chapters) {
		t.Fatalf("all closure: %+v", closure)
	}
	for i, id := range chapters {
		if closure.Tasks[i].LogicalKey != "scene-analysis:"+id {
			t.Fatalf("manuscript order lost: %+v", closure.Tasks)
		}
	}
	assertMinimalTopological(t, closure.Tasks)
}

func TestClosureRejectsInvalidScopeAndGoals(t *testing.T) {
	for _, tc := range []struct {
		name     string
		request  analysis.Request
		chapters []string
	}{
		{"empty manuscript", analysis.Request{Goals: []string{"scene-analysis"}}, nil},
		{"duplicate chapter", analysis.Request{Goals: []string{"scene-analysis"}}, []string{"ch-0001", "ch-0001"}},
		{"blank chapter", analysis.Request{Goals: []string{"scene-analysis"}}, []string{""}},
		{"padded chapter", analysis.Request{Goals: []string{"scene-analysis"}}, []string{" ch-0001"}},
		{"unknown scope", analysis.Request{Goals: []string{"scene-analysis"}, ChapterID: "missing"}, orderedChapters},
		{"unknown goal", analysis.Request{Goals: []string{"unknown"}}, orderedChapters},
		{"no goals", analysis.Request{}, orderedChapters},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := analysis.BuildClosure(tc.request, tc.chapters); err == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}
}

func assertMinimalTopological(t *testing.T, tasks []analysis.Work) {
	t.Helper()
	seen := map[string]bool{}
	for _, task := range tasks {
		if seen[task.LogicalKey] {
			t.Fatalf("duplicate work %s", task.LogicalKey)
		}
		for _, dependency := range task.Dependencies {
			if !seen[dependency] {
				t.Fatalf("dependency %s is absent or ordered after %s", dependency, task.LogicalKey)
			}
		}
		seen[task.LogicalKey] = true
	}
}
