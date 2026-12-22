//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs direct, shell, and captured-output command examples.
func Default() error {
	task.Deps(Direct, Shell, Capture)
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
