package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

// newRetiredAskCmd deliberately keeps the old command name as an actionable
// migration error. Story v0.2 retrieves and validates evidence; the host bot
// performs any natural-language answer in its own conversation.
func newRetiredAskCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "ask <question>",
		Short:  "Retired in favor of evidence retrieval with your host agent",
		Hidden: true,
		Args:   cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return fmt.Errorf("story ask is retired in v0.2: use 'story context' to retrieve bounded evidence, then ask your host agent; restore a v0.1 backup to use embedded provider execution")
		},
	}
}
