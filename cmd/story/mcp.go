package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/mcpserver"
)

func newMCPCmd() *cobra.Command {
	root := &cobra.Command{Use: "mcp", Short: "Connect a local host agent to Story"}
	root.AddCommand(&cobra.Command{
		Use:   "serve",
		Short: "Serve the chapter analysis preview over MCP stdio",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !cmd.Flags().Changed("project") || !filepath.IsAbs(flags.projectDir) {
				return fmt.Errorf("%w: mcp serve requires an explicit absolute --project path", errInvalidArguments)
			}
			ws, err := openWorkspace(nil, nil)
			if err != nil {
				return err
			}
			stdin := cmd.InOrStdin()
			input, ok := stdin.(io.ReadCloser)
			if !ok {
				input = io.NopCloser(stdin)
			}
			err = mcpserver.Serve(cmd.Context(), ws, input, writerWithoutClose{cmd.OutOrStdout()})
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		},
	})
	return root
}

type writerWithoutClose struct{ io.Writer }

func (writerWithoutClose) Close() error { return nil }
