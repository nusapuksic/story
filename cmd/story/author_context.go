package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/spf13/cobra"
)

func newAuthorCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "author", Short: "Manage explicitly authorized author knowledge"}
	context := &cobra.Command{Use: "context", Short: "Inspect, propose, or apply author-context journal entries"}
	context.AddCommand(&cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		p, err := openProject()
		if err != nil {
			return err
		}
		entries, err := authorcontext.List(p.Dir)
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(entries)
		}
		for _, entry := range entries {
			info("%s [%s] %s: %s", entry.ID, entry.Status, entry.Kind, entry.Text)
		}
		return nil
	}})
	var history bool
	show := &cobra.Command{Use: "show <entry-id>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		p, err := openProject()
		if err != nil {
			return err
		}
		if history {
			entries, err := authorcontext.History(p.Dir, args[0])
			if err != nil {
				return err
			}
			return printJSON(entries)
		}
		entry, err := authorcontext.Show(p.Dir, args[0])
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(entry)
		}
		info("%s revision %s [%s] %s: %s", entry.ID, entry.RevisionID, entry.Status, entry.Kind, entry.Text)
		return nil
	}}
	show.Flags().BoolVar(&history, "history", false, "include immutable historical revisions")
	context.AddCommand(show, newAuthorContextMutationCmd(false), newAuthorContextMutationCmd(true))
	cmd.AddCommand(context)
	return cmd
}

func newAuthorContextMutationCmd(apply bool) *cobra.Command {
	var file, actor, source string
	name, description := "propose", "Validate a proposed author-context change without writing"
	if apply {
		name, description = "apply", "Append an explicitly authorized author-context change"
	}
	cmd := &cobra.Command{Use: name, Short: description, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if file == "" {
			return fmt.Errorf("--file is required")
		}
		if apply && (actor == "" || source == "") {
			return fmt.Errorf("apply requires --authorized-by and --authorization-source recording explicit author approval")
		}
		proposal, err := readAuthorProposal(file)
		if err != nil {
			return err
		}
		p, err := openProject()
		if err != nil {
			return err
		}
		if !apply {
			validated, err := authorcontext.Propose(p.Dir, proposal)
			if err != nil {
				return err
			}
			return printJSON(validated)
		}
		entry, err := authorcontext.Apply(p.Dir, proposal, authorcontext.Authorization{Actor: actor, Source: source})
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(entry)
		}
		info("Applied author context %s revision %s (%s).", entry.ID, entry.RevisionID, entry.Status)
		return nil
	}}
	cmd.Flags().StringVar(&file, "file", "", "proposal JSON file (action, kind, entry_id, base_revision_id, text)")
	if apply {
		cmd.Flags().StringVar(&actor, "authorized-by", "", "author who explicitly approved this change")
		cmd.Flags().StringVar(&source, "authorization-source", "", "reference to the author's explicit approval")
	}
	return cmd
}

func readAuthorProposal(path string) (authorcontext.Proposal, error) {
	f, err := os.Open(path)
	if err != nil {
		return authorcontext.Proposal{}, err
	}
	defer f.Close()
	const maxBytes = 128 * 1024
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return authorcontext.Proposal{}, err
	}
	if len(data) > maxBytes {
		return authorcontext.Proposal{}, fmt.Errorf("author-context proposal exceeds %d bytes", maxBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var proposal authorcontext.Proposal
	if err := decoder.Decode(&proposal); err != nil {
		return proposal, fmt.Errorf("decode author-context proposal: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return proposal, fmt.Errorf("author-context proposal must contain exactly one JSON object")
	}
	return proposal, nil
}
