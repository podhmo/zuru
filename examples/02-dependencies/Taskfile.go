//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default runs a small parallel fanout.
func Default() error {
	task.Deps(
		task.F(Work, "api"),
		task.F(Work, "worker"),
		task.F(Work, "batch"),
	)
	task.Log("fanout complete")
	return nil
}

// Work is a parameterized dependency task.
func Work(name string) error {
	task.Log("work started", name)
	if err := task.Sh("sleep 0.1"); err != nil {
		return err
	}
	task.Log("work finished", name)
	return nil
}

// Serial runs dependencies one at a time.
func Serial() error {
	task.SerialDeps(
		task.F(Step, "first"),
		task.F(Step, "second"),
		task.F(Step, "third"),
	)
	return nil
}

// Step is used by the serial dependency example.
func Step(name string) error {
	task.Log("step", name)
	return nil
}

// Dedup demonstrates that one invocation claims a repeated dependency once.
func Dedup() error {
	task.Deps(Shared)
	task.Deps(Shared)
	task.Log("shared dependency requested twice")
	return nil
}

// Shared is the deduplicated dependency.
func Shared() error {
	task.Log("shared ran")
	return nil
}
