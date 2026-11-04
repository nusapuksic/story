package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/retrieval"
	"github.com/nusapuksic/story/internal/reviewlog"
)

var analysisGoals = []string{
	"scene-analysis", "chapter-summary", "book-summary", "character-map", "role-analysis", "semantic-review",
}

func runAgentCompile(goal, layer, chapterID string, all, plan bool, resume string, force bool) error {
	return runAgentCompileWithContext(goal, layer, chapterID, all, plan, resume, force, false)
}

func runAgentCompileWithContext(goal, layer, chapterID string, all, plan bool, resume string, force, withAuthorContext bool) error {
	p, err := openProject()
	if err != nil {
		return err
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		return err
	}
	defer repo.Close()
	if resume != "" {
		if goal != "" || layer != "" || all || plan || chapterID != "" || force || withAuthorContext {
			return fmt.Errorf("--resume only accepts an explicit run ID; do not combine it with scope-selection flags")
		}
		return emitNextTask(repo, resume)
	}
	goals, err := selectedGoals(goal, layer, all)
	if err != nil {
		if goal == "" && layer == "" && !all {
			return printGoalCatalog()
		}
		return err
	}
	if len(goals) == 0 {
		return printGoalCatalog()
	}
	if chapterID != "" && containsGoal(goals, "book-summary") && !all {
		return fmt.Errorf("book-summary with --chapter requires explicit scope expansion; re-run with --all or select chapter-summary")
	}
	// Capture the author signature and issue work under the same mutation lock
	// used by journal application. A plan remains a read-only preview.
	if !plan {
		release, err := reviewlog.LockProject(p.Dir)
		if err != nil {
			return err
		}
		defer release()
	}
	sourceSignature, err := manuscriptSignature(p)
	if err != nil {
		return err
	}
	scopeData := map[string]any{"chapter_id": chapterID, "goals": goals}
	contextSignature := ""
	if withAuthorContext {
		contextSignature, err = authorcontext.Signature(p.Dir)
		if err != nil {
			return err
		}
		scopeData["context_signature"] = contextSignature
	}
	scope, err := json.Marshal(scopeData)
	if err != nil {
		return err
	}
	tasks := make([]manuscriptrepo.TaskDefinition, 0, len(goals))
	for _, g := range goals {
		instruction := taskInstruction(g, chapterID, sourceSignature)
		if contextSignature != "" {
			instruction += " Retrieve author context separately with story context --basis both; author declarations are not manuscript proof. Input author-context signature: " + contextSignature + "."
		}
		tasks = append(tasks, manuscriptrepo.TaskDefinition{Signature: signature(g, string(scope), sourceSignature), Instruction: instruction})
	}
	if plan {
		return emitPlan(goals, chapterID, sourceSignature, tasks)
	}
	requestSignature := signature(strings.Join(goals, ","), string(scope), sourceSignature)
	if force {
		// A force request is deliberately distinct while leaving previously
		// validated candidates and their author decisions inspectable.
		requestSignature = signature(requestSignature, "force", fmt.Sprintf("%d", len(tasks)))
	}
	run, created, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: requestSignature, Goal: strings.Join(goals, ","), ScopeJSON: string(scope), SourceSignature: sourceSignature, Tasks: tasks})
	if err != nil {
		return err
	}
	if err := validateTaskContext(p.Dir, repo, run.ID); err != nil {
		return err
	}
	task, err := repo.NextTask(run.ID)
	if err != nil {
		return err
	}
	if flags.jsonOut {
		return printJSON(map[string]any{"run": run, "created": created, "next_task": task})
	}
	if created {
		info("Prepared host-agent run %s (%s).", run.ID, run.Goal)
	} else {
		info("Reusing matching host-agent run %s (%s).", run.ID, run.Goal)
	}
	return emitTaskResult(repo, run.ID, task)
}

func selectedGoals(goal, layer string, all bool) ([]string, error) {
	if all && (goal != "" || layer != "") {
		return nil, errors.New("--all cannot be combined with --goal or --layer")
	}
	if all {
		return append([]string(nil), analysisGoals...), nil
	}
	if goal != "" {
		if !containsGoal(analysisGoals, goal) {
			return nil, fmt.Errorf("unknown goal %q; choose one of: %s", goal, strings.Join(analysisGoals, ", "))
		}
		return []string{goal}, nil
	}
	if layer != "" {
		mapping := map[string]string{
			"scenes": "scene-analysis", "scene-cards": "scene-analysis", "summaries": "chapter-summary",
			"entities": "character-map", "character-identities": "character-map", "principals": "role-analysis", "verification": "semantic-review",
		}
		mapped, ok := mapping[layer]
		if !ok {
			return nil, fmt.Errorf("unsupported analysis layer %q", layer)
		}
		return []string{mapped}, nil
	}
	return nil, nil
}

func printGoalCatalog() error {
	if flags.jsonOut {
		return printJSON(map[string]any{"goals": analysisGoals, "hint": "choose --goal, --layer, or --all; add --plan to preview without creating a run"})
	}
	info("Choose analysis work with --goal, --layer, or --all:")
	for _, goal := range analysisGoals {
		info("  %s", goal)
	}
	info("Use 'story compile --plan --goal <goal> [--chapter <id>]' to preview dependencies.")
	return nil
}

func emitPlan(goals []string, chapterID, sourceSignature string, tasks []manuscriptrepo.TaskDefinition) error {
	if flags.jsonOut {
		return printJSON(map[string]any{"goals": goals, "chapter_id": chapterID, "source_signature": sourceSignature, "tasks": tasks, "mutating": false, "required_scope_expansion": nil})
	}
	info("Plan (no run created): goals=%s chapter=%s", strings.Join(goals, ", "), chapterID)
	for index, task := range tasks {
		info("  %d. %s", index+1, task.Instruction)
	}
	return nil
}

func emitNextTask(repo *manuscriptrepo.Repository, runID string) error {
	release, err := reviewlog.LockProject(flags.projectDir)
	if err != nil {
		return err
	}
	defer release()
	if err := validateTaskContext(flags.projectDir, repo, runID); err != nil {
		return err
	}
	task, err := repo.NextTask(runID)
	if err != nil {
		return err
	}
	return emitTaskResult(repo, runID, task)
}

func emitTaskResult(repo *manuscriptrepo.Repository, runID string, task *manuscriptrepo.Task) error {
	status, err := repo.Status(runID)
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
	info("Submit a schema-valid JSON result with: story tasks submit %s --file result.json", task.ID)
	return nil
}

func taskInstruction(goal, chapterID, sourceSignature string) string {
	scope := "the complete requested scope"
	if chapterID != "" {
		scope = "chapter " + chapterID
	}
	return fmt.Sprintf("Perform %s for %s. Retrieve evidence first with story context; distinguish manuscript evidence from author context, retain uncertainty, and return JSON with citations. Input source signature: %s.", goal, scope, sourceSignature)
}

func manuscriptSignature(p *project.Project) (string, error) {
	return retrieval.SourceSignature(p)
}

func signature(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func containsGoal(goals []string, goal string) bool {
	for _, candidate := range goals {
		if candidate == goal {
			return true
		}
	}
	return false
}
