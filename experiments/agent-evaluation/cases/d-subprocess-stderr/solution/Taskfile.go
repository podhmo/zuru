//go:build task

package main

import (
	"os"

	"github.com/podhmo/zuru/task"
)

// Default generates and checks a file.
func Default() error {
	if err := os.WriteFile("generated.txt", []byte("generated"), 0644); err != nil {
		return err
	}
	if err := task.Sh("test -f generated.txt || { printf 'compile error: missing generated file\n' >&2; exit 2; }"); err != nil {
		return err
	}
	task.Log("generated ready")
	return nil
}
