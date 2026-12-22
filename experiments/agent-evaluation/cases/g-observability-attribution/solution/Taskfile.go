//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs verification.
func Default() error {
	task.Deps(Verify)
	return nil
}

// Verify fails intentionally for observability evaluation.
func Verify() error {
	return task.Sh("printf 'verify failed\n' >&2; exit 7")
}
