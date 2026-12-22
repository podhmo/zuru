//go:build task

package main

import (
	"fmt"

	"github.com/podhmo/zuru/task"
)

// Default branches on replayed command output.
func Default() error {
	out, err := task.Output("printf", "fixture-ready")
	if err != nil {
		return err
	}
	if out != "fixture-ready" {
		return fmt.Errorf("unexpected command output %q", out)
	}
	task.Log("control-flow ready branch")
	return nil
}
