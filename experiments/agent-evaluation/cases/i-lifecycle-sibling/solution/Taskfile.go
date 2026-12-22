//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default starts one failing and one slow dependency.
func Default() error {
	task.Deps(FailFast, Slow)
	return nil
}

// FailFast fails quickly.
func FailFast() error {
	return task.Sh("printf 'fast failure\n' >&2; exit 7")
}

// Slow writes a marker after a short delay.
func Slow() error {
	if err := task.Sh("sleep 0.2; printf done > slow-marker.txt"); err != nil {
		return err
	}
	task.Log("slow closed")
	return nil
}
