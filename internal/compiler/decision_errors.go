package compiler

import (
	"errors"

	"github.com/nusapuksic/story/internal/decision"
)

// Only a server-declared context overflow is an abstention. Network failures,
// missing models, and malformed requests terminate compilation with recovery
// information instead of silently producing weaker canonical artifacts.
func isDecisionStateTruncated(err error) bool {
	if errors.Is(err, decision.ErrStateTruncated) {
		return true
	}
	var apiErr *decision.APIError
	return errors.As(err, &apiErr) && apiErr.Code == "STATE_TRUNCATED"
}
