package main

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
)

var errStaleTaskContext = errors.New("stale task author-context signature")

// Context signatures are opt-in immutable run inputs. Older generic runs and
// manuscript-only work have no dependency on author declarations.
func validateTaskContext(projectDir string, repo *manuscriptrepo.Repository, runID string) error {
	status, err := repo.Status(runID)
	if err != nil {
		return err
	}
	if status.Run.Status == manuscriptrepo.RunStatusCompleted || status.Run.Status == manuscriptrepo.RunStatusCancelled {
		return nil
	}
	var scope struct {
		ContextSignature string `json:"context_signature"`
	}
	if err := json.Unmarshal([]byte(status.Run.ScopeJSON), &scope); err != nil {
		return fmt.Errorf("read task scope: %w", err)
	}
	if scope.ContextSignature == "" {
		return nil
	}
	current, err := authorcontext.Signature(projectDir)
	if err != nil {
		return err
	}
	if current != scope.ContextSignature {
		return fmt.Errorf("%w: run %s consumed %s; re-plan with current author context", errStaleTaskContext, runID, scope.ContextSignature)
	}
	return nil
}
