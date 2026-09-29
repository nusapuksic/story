package compiler

import (
	"encoding/json"
	"fmt"

	"github.com/nusapuksic/story/internal/store"
)

// A full Laya compile needs a card for every scene and at least one named
// signal for entity resolution. Otherwise downstream layers can appear to
// succeed with zero identities before the book summary fails hours later.
func validateFullSceneCardCoverage(st *store.Store) error {
	scenes, err := st.AllScenes()
	if err != nil {
		return err
	}
	cards, err := st.AllSceneCards()
	if err != nil {
		return err
	}
	return assessSceneCardCoverage(scenes, cards)
}

func assessSceneCardCoverage(scenes []store.SceneRow, cards []store.SceneCardRow) error {
	if len(scenes) == 0 {
		return nil
	}
	byID := make(map[string]store.SceneCardRow, len(cards))
	for _, card := range cards {
		byID[card.SceneID] = card
	}
	missing := 0
	withNames := 0
	withCharacters := 0
	for _, scene := range scenes {
		card, ok := byID[scene.ID]
		if !ok || card.Status == SceneCardStatusSkipped {
			missing++
			continue
		}
		var signals struct {
			POV          []string `json:"pov"`
			Participants []string `json:"participants"`
			Entities     []string `json:"entities"`
		}
		if err := json.Unmarshal([]byte(card.RawJSON), &signals); err != nil {
			return fmt.Errorf("scene card %s has invalid stored JSON: %w", scene.ID, err)
		}
		if len(signals.POV)+len(signals.Participants)+len(signals.Entities) > 0 {
			withNames++
		}
		if len(signals.POV)+len(signals.Participants) > 0 {
			withCharacters++
		}
	}
	if missing > 0 {
		return fmt.Errorf("scene-card extraction is incomplete: %d of %d scenes lack a usable card; inspect skipped scenes in the run audit, then run `story compile --force`", missing, len(scenes))
	}
	if withNames == 0 {
		return fmt.Errorf("scene-card extraction produced no character or entity signals across %d scenes; inspect the run's raw responses and reduce scene size or change the extraction model before `story compile --force`", len(scenes))
	}
	if withCharacters == 0 {
		return fmt.Errorf("scene-card extraction produced no participant or POV signals across %d scenes, so character roles cannot be built; inspect the run's raw responses before `story compile --force`", len(scenes))
	}
	return nil
}
