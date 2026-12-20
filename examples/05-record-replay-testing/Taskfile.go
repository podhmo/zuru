//go:build task

package main

import (
	"fmt"

	"github.com/podhmo/zuru/task"
)

func classifyOutput(out string) string {
	switch out {
	case "fixture-ready":
		return "ready branch"
	case "":
		return "empty branch"
	default:
		return "unexpected branch"
	}
}

// Default branches on captured command output and can be replayed.
func Default() error {
	out, err := task.Output("printf", "fixture-ready")
	if err != nil {
		return err
	}
	branch := classifyOutput(out)
	task.Log("control-flow", branch)
	if branch != "ready branch" {
		return fmt.Errorf("unexpected command output %q", out)
	}
	return nil
}
