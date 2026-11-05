package analysis

import (
	"testing"

	"github.com/nusapuksic/story/internal/retrieval"
	"github.com/nusapuksic/story/internal/review"
)

func TestRejectedEffectiveCandidateRequiresSelectionOrExplicitRefresh(t *testing.T) {
	p, _ := inputProject(t)
	service := New(p)
	request := Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"}
	a := finishCandidateRun(t, service, startServiceTask(t, service, request))[0]
	reviews := review.Open(p)
	item, err := reviews.Show("candidate:" + a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reviews.Decide(item.Target, "reject", item.BaseHash, item.Revision, "unsupported proposal"); err != nil {
		t.Fatal(err)
	}
	plan, err := service.Plan(request)
	if err != nil || len(plan.SelectionRequired) != 1 {
		t.Fatalf("rejected output silently reused: %+v %v", plan, err)
	}
	evidence, err := service.Context("*", retrieval.EvidenceOptions{ChapterID: "ch-0001"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, missing := range evidence.MissingAnalysis {
		if missing.Kind == "scene-analysis" && missing.Reason == "selected_output_review_rejected" {
			found = true
		}
	}
	if !found {
		t.Fatalf("rejected evidence usable inventory: %+v", evidence.MissingAnalysis)
	}
	request.Force = true
	if _, err := service.Start(request); err != nil {
		t.Fatalf("explicit refresh blocked: %v", err)
	}
}
