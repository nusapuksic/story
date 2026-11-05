package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/retrieval"
)

func runAgentCompile(goal, layer, chapterID string, all, plan bool, resume string, force bool) error {
	return runAgentCompileOptions(goal, layer, chapterID, all, plan, resume, force, false, false)
}

func runAgentCompileWithContext(goal, layer, chapterID string, all, plan bool, resume string, force, authorContext bool) error {
	return runAgentCompileOptions(goal, layer, chapterID, all, plan, resume, force, authorContext, false)
}

func runAgentCompileOptions(goal, layer, chapterID string, all, plan bool, resume string, force, authorContext, expandScope bool) error {
	if resume != "" && (goal != "" || layer != "" || chapterID != "" || all || plan || force || authorContext || expandScope) {
		return fmt.Errorf("--resume accepts only an explicit run ID; do not combine it with scope-selection flags")
	}
	goals, err := analysis.SelectGoals(goal, layer, all)
	if err != nil {
		return err
	}
	if len(goals) == 0 && resume == "" {
		return printGoalCatalog()
	}
	service, err := openAnalysisService()
	if err != nil {
		return err
	}
	if resume != "" {
		task, err := service.Next(resume)
		if err != nil {
			return err
		}
		return emitTaskResult(service, resume, task)
	}
	request := analysis.Request{Goals: goals, ChapterID: chapterID, ExpandScope: expandScope, Force: force, AuthorContext: authorContext}
	if plan {
		result, err := service.Plan(request)
		if err != nil {
			return err
		}
		return emitPlan(result)
	}
	result, err := service.Start(request)
	if err != nil {
		if (errors.Is(err, analysis.ErrScopeExpansion) || errors.Is(err, analysis.ErrSelectionRequired)) && flags.jsonOut {
			if outputErr := printJSON(result.Plan); outputErr != nil {
				return outputErr
			}
		}
		return err
	}
	if flags.jsonOut {
		return printJSON(result)
	}
	if result.Created {
		info("Prepared host-agent run %s (%s).", result.Run.ID, result.Run.Goal)
	} else {
		info("Reusing matching host-agent run %s (%s).", result.Run.ID, result.Run.Goal)
	}
	return emitTaskResult(service, result.Run.ID, result.NextTask)
}

func openAnalysisService() (*analysis.Service, error) {
	p, err := openProject()
	if err != nil {
		return nil, err
	}
	return analysis.New(p), nil
}

func printGoalCatalog() error {
	goals := analysis.Goals()
	if flags.jsonOut {
		return printJSON(map[string]any{"goals": goals, "hint": "choose --goal, --layer, or --all; add --plan to preview without creating a run"})
	}
	info("Choose analysis work with --goal, --layer, or --all:")
	for _, goal := range goals {
		info("  %s", goal)
	}
	info("Use 'story compile --plan --goal <goal> [--chapter <id>]' to preview dependencies.")
	return nil
}

func emitPlan(plan analysis.Plan) error {
	if flags.jsonOut {
		return printJSON(plan)
	}
	for _, selection := range plan.SelectionRequired {
		info("Selection required for %s: %s", selection.LogicalKey, selection.Reason)
	}
	info("Plan (no run created): goals=%s scope=%s", strings.Join(plan.Goals, ", "), strings.Join(plan.SearchedChapterScope, ", "))
	if plan.RequiredScopeExpansion != nil {
		info("Scope expansion required: %s", plan.RequiredScopeExpansion.Reason)
		info("Required chapters: %s", strings.Join(plan.RequiredScopeExpansion.RequiredChapterIDs, ", "))
		return nil
	}
	for _, output := range plan.Outputs {
		info("  %s: %s (%s)", output.LogicalKey, output.State, output.Reason)
	}
	for index, task := range plan.Tasks {
		info("  Task %d: %s", index+1, task.LogicalKey)
	}
	return nil
}

func emitTaskResult(service *analysis.Service, runID string, task *analysis.TaskView) error {
	status, err := service.Status(runID)
	if err != nil {
		return err
	}
	if flags.jsonOut {
		return printJSON(map[string]any{"status": status, "next_task": task})
	}
	if task == nil {
		info("Run %s is %s. Completed=%d cancelled=%d.", runID, status.Run.Status, status.TaskCounts.Completed, status.TaskCounts.Cancelled)
		return nil
	}
	info("Run %s needs host-agent submission for task %s:", runID, task.ID)
	info("%s", task.Instruction)
	if task.Contract != nil {
		info("Use --json to retrieve the full response schema, exact evidence window, and prerequisite results.")
	}
	info("Submit JSON with: story tasks submit %s --file result.json", task.ID)
	return nil
}

// Context has a whole-project signature; issued analysis contracts additionally
// provide a scoped signature so unrelated chapter edits need not stale work.
func manuscriptSignature(p *project.Project) (string, error) { return retrieval.SourceSignature(p) }
