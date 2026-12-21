//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default emits a semantic log and ordinary command output.
func Default() error {
	task.Log("output format demo")
	return task.Sh("printf 'routine command output\\n'")
}

// Fail intentionally fails to show quiet-mode diagnostics.
func Fail() error {
	return task.Sh("printf 'quiet failure detail\\n' >&2; exit 7")
}
