package main

import (
	"fmt"
	"io"
	"os"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/spf13/cobra"
)

func newTasksCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "tasks", Short: "Inspect, submit, or cancel durable host-agent tasks"}
	cmd.AddCommand(newTasksNextCmd(), newTasksStatusCmd(), newTasksSubmitCmd(), newTasksCancelCmd())
	return cmd
}

func newTasksNextCmd() *cobra.Command {
	return &cobra.Command{Use: "next <run-id>", Short: "Return the issued or next ready task", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		service, err := openAnalysisService()
		if err != nil {
			return err
		}
		task, err := service.Next(args[0])
		if err != nil {
			return err
		}
		return emitTaskResult(service, args[0], task)
	}}
}

func newTasksStatusCmd() *cobra.Command {
	return &cobra.Command{Use: "status <run-id>", Short: "Show task state and input freshness without issuing work", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		service, err := openAnalysisService()
		if err != nil {
			return err
		}
		status, err := service.Status(args[0])
		if err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(status)
		}
		info("Run %s: %s (ready=%d issued=%d completed=%d cancelled=%d)", status.Run.ID, status.Run.Status, status.TaskCounts.Ready, status.TaskCounts.Issued, status.TaskCounts.Completed, status.TaskCounts.Cancelled)
		for _, task := range status.Tasks {
			info("  %s %s: %s %s", task.ID, task.LogicalKey, task.Freshness, task.Reason)
		}
		return nil
	}}
}

func newTasksSubmitCmd() *cobra.Command {
	var file, key string
	cmd := &cobra.Command{Use: "submit <task-id>", Short: "Validate one bounded host-agent JSON result", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if file == "" {
			return fmt.Errorf("--file is required")
		}
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, analysis.MaxSubmissionBytes+1))
		if err != nil {
			return err
		}
		if len(data) > analysis.MaxSubmissionBytes {
			return fmt.Errorf("submission exceeds %d bytes", analysis.MaxSubmissionBytes)
		}
		service, err := openAnalysisService()
		if err != nil {
			return err
		}
		if err := service.Submit(args[0], key, data); err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(map[string]any{"task_id": args[0], "status": "completed"})
		}
		info("Validated and stored result for %s. Request the next task explicitly when ready.", args[0])
		return nil
	}}
	cmd.Flags().StringVar(&file, "file", "", "JSON result file produced by the host agent")
	cmd.Flags().StringVar(&key, "key", "", "optional idempotency key; reuse only for the exact same result bytes")
	return cmd
}

func newTasksCancelCmd() *cobra.Command {
	return &cobra.Command{Use: "cancel <run-id>", Short: "Cancel unfinished tasks while preserving history", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		service, err := openAnalysisService()
		if err != nil {
			return err
		}
		if err := service.Cancel(args[0]); err != nil {
			return err
		}
		if flags.jsonOut {
			return printJSON(map[string]any{"run_id": args[0], "status": "cancelled"})
		}
		info("Cancelled unfinished tasks for run %s.", args[0])
		return nil
	}}
}
