//go:build task

package main

import (
	"os"

	"github.com/podhmo/zuru/task"
)

// Default writes a result artifact.
func Default() error {
	if err := os.MkdirAll("out", 0755); err != nil {
		return err
	}
	if err := os.WriteFile("wrong/result.txt", []byte("result"), 0644); err != nil {
		return err
	}
	task.Log("result written")
	return nil
}
