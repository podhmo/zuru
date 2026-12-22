//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs the bootstrap pipeline.
func Default() error {
	task.Log("pipeline done")
	return nil
}
