package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
)

// newTasksCmd exposes the complete explicit host-agent loop to shells and
// local integrations. It never performs inference or starts background work.
func newTasksCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "tasks", Short: "Inspect, submit, or cancel durable host-agent tasks"}
	cmd.AddCommand(newTasksNextCmd(), newTasksStatusCmd(), newTasksSubmitCmd(), newTasksCancelCmd())
	return cmd
}

func openTaskRepository() (*manuscriptrepo.Repository, error) {
	p, err := openProject()
	if err != nil {
		return nil, err
	}
	return manuscriptrepo.Open(p.Path(project.StoryDBPath))
}

func newTasksNextCmd() *cobra.Command {
	return &cobra.Command{Use: "next <run-id>", Short: "Return the issued or next ready task", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		repo, err := openTaskRepository()
		if err != nil {
			return err
		}
		defer repo.Close()
		return emitNextTask(repo, args[0])
	}}
}

func newTasksStatusCmd() *cobra.Command {
	return &cobra.Command{Use: "status <run-id>", Short: "Show read-only task counts and run state", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		repo, err := openTaskRepository()
		if err != nil {
			return err
		}
		defer repo.Close()
		status, err := repo.Status(args[0])
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(status)
		}
		info("Run %s: %s (ready=%d issued=%d completed=%d cancelled=%d)", status.Run.ID, status.Run.Status, status.TaskCounts.Ready, status.TaskCounts.Issued, status.TaskCounts.Completed, status.TaskCounts.Cancelled)
		return nil
	}}
}

func newTasksSubmitCmd() *cobra.Command {
	var file string
	cmd := &cobra.Command{Use: "submit <task-id>", Short: "Submit one host-agent JSON result", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if file == "" {
			return fmt.Errorf("--file is required; Story accepts a bounded JSON submission rather than provider output")
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("read submission %s: %w", file, err)
		}
		release, err := reviewlog.LockProject(flags.projectDir)
		if err != nil {
			return err
		}
		defer release()
		repo, err := openTaskRepository()
		if err != nil {
			return err
		}
		defer repo.Close()
		task, err := repo.TaskByID(args[0])
		if err != nil {
			return err
		}
		if task.Status != manuscriptrepo.RunStatusCompleted {
			if err := validateTaskContext(flags.projectDir, repo, task.RunID); err != nil {
				return err
			}
		}
		if err := repo.Submit(args[0], signature(args[0], string(data)), string(data)); err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(map[string]any{"task_id": args[0], "status": "completed"})
		}
		info("Accepted structurally valid submission for %s. Request the next task explicitly when ready.", args[0])
		return nil
	}}
	cmd.Flags().StringVar(&file, "file", "", "JSON result file produced by the host agent")
	return cmd
}

func newTasksCancelCmd() *cobra.Command {
	return &cobra.Command{Use: "cancel <run-id>", Short: "Cancel unfinished tasks while preserving history", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		repo, err := openTaskRepository()
		if err != nil {
			return err
		}
		defer repo.Close()
		if err := repo.Cancel(args[0]); err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(map[string]any{"run_id": args[0], "status": "cancelled"})
		}
		info("Cancelled unfinished tasks for run %s.", args[0])
		return nil
	}}
}
