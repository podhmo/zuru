//go:build task

package main

import (
	"fmt"

	"github.com/podhmo/zuru/task"
)

// Default runs direct, shell, and captured-output command examples.
func Default() error {
	task.Deps(Direct, Shell, Capture, OrdinaryOutput)
	return nil
}

// Direct executes a program without a shell.
func Direct() error {
	return task.Run("go", "version")
}

// Shell uses shell syntax and streams stdout and stderr separately.
func Shell() error {
	return task.Sh("printf 'shell stdout\\n'; printf 'shell stderr\\n' >&2")
}

// Capture uses stdout as a control-flow value instead of streaming it.
func Capture() error {
	out, err := task.Output("sh", "-c", "printf captured-value; printf capture-warning >&2")
	if err != nil {
		return err
	}
	task.Log("captured", out, "length", len(out))
	return nil
}

// OrdinaryOutput compares script output with semantic task logs.
func OrdinaryOutput() error {
	fmt.Println("ordinary script output")
	task.Log("semantic fact")
	return nil
}

// FailCommand intentionally returns a failing subprocess for diagnostics.
func FailCommand() error {
	return task.Sh("printf 'intentional command failure\\n' >&2; exit 7")
}
