package compiler

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/nusapuksic/story/internal/project"
	storyprompts "github.com/nusapuksic/story/internal/prompts"
)

// DecisionTemplateSignature covers the fixed decision questions and the
// scene-card schema that supplies their evidence. Compile manifests use it to
// invalidate decision-dependent artifacts across all layers.
func DecisionTemplateSignature(p *project.Project) string {
	clarification := loadCompilerPrompt(p, storyprompts.DecisionQuestions)
	extraction := loadCompilerPrompt(p, storyprompts.SceneExtraction)
	parts := []string{
		"scene-card-claim-schema-v3",
		boundaryDecisionVersion,
		claimDecisionVersion,
		entityDecisionTemplateVersion,
		characterIdentityDecisionTemplateVersion,
		principalDecisionTemplateVersion,
		clarification.Version,
		clarification.Content,
		extraction.Version,
		extraction.Content,
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "sha256:" + hex.EncodeToString(sum[:])
}
