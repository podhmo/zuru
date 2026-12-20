//go:build task

package main

import (
	"os"

	"github.com/podhmo/zuru/task"
)

// Build reports the subdirectory working directory.
func Build() error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	task.Log("worker cwd", wd)
	return nil
}
