// Package analysis prepares explicit, sequential analysis work for an external
// host. Planning is deterministic and never invokes an inference runtime.
package analysis

import (
	"errors"
	"fmt"
	"strings"
)

type goalDefinition struct {
	kind         string
	dependencies []string
	global       bool
}

// Registry order is part of deterministic plan ordering. Dependencies are
// fixed in code; host submissions cannot introduce goals or widen scope.
var goalRegistry = []goalDefinition{
	{kind: "scene-analysis"},
	{kind: "chapter-summary", dependencies: []string{"scene-analysis"}},
	{kind: "book-summary", dependencies: []string{"chapter-summary"}, global: true},
	{kind: "character-map", dependencies: []string{"scene-analysis"}},
	{kind: "role-analysis", dependencies: []string{"character-map", "chapter-summary"}},
	{kind: "semantic-review", dependencies: []string{"chapter-summary", "role-analysis"}},
}

// Goals returns the supported host analysis goals in stable catalog order.
func Goals() []string {
	result := make([]string, 0, len(goalRegistry))
	for _, goal := range goalRegistry {
		result = append(result, goal.kind)
	}
	return result
}

// SelectGoals resolves public goal/layer selection without creating work.
// An empty selection is the read-only catalog request.
func SelectGoals(goal, layer string, all bool) ([]string, error) {
	if all && (goal != "" || layer != "") {
		return nil, errors.New("--all cannot be combined with --goal or --layer")
	}
	if goal != "" && layer != "" {
		return nil, errors.New("--goal cannot be combined with --layer")
	}
	if all {
		return Goals(), nil
	}
	if goal != "" {
		if _, ok := definition(goal); !ok {
			return nil, fmt.Errorf("unknown goal %q; choose one of: %s", goal, strings.Join(Goals(), ", "))
		}
		return []string{goal}, nil
	}
	if layer != "" {
		aliases := map[string]string{
			"scenes": "scene-analysis", "scene-cards": "scene-analysis", "summaries": "chapter-summary",
			"entities": "character-map", "character-identities": "character-map", "principals": "role-analysis", "verification": "semantic-review",
		}
		mapped, ok := aliases[layer]
		if !ok {
			return nil, fmt.Errorf("unsupported analysis layer %q", layer)
		}
		return []string{mapped}, nil
	}
	return []string{}, nil
}

func definition(kind string) (goalDefinition, bool) {
	for _, goal := range goalRegistry {
		if goal.kind == kind {
			return goal, true
		}
	}
	return goalDefinition{}, false
}
