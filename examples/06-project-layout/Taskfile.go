//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default uses a helper from task_helpers.go.
func Default() error {
	task.Log(helperMessage("layout"))
	return nil
}

// Worker delegates to the worker subdirectory through recursive zuru.
func Worker() error {
	return task.Run("zuru", "run", "--format", "jsonl", "-f", "worker/Taskfile.go", "Build")
}

// WorkerIn delegates with an explicit subprocess working directory.
func WorkerIn() error {
	return task.RunIn("worker", "zuru", "run", "--format", "jsonl", "-f", "Taskfile.go", "Build")
}
