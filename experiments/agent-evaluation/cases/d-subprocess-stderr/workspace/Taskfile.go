//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default checks a generated file.
func Default() error {
	if err := task.Sh("test -f generated.txt || { printf 'compile error: missing generated file\n' >&2; exit 2; }"); err != nil {
		return err
	}
	task.Log("generated ready")
	return nil
}
