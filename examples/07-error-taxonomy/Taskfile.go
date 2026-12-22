//go:build task

package main

import (
	"fmt"

	"github.com/podhmo/zuru/task"
)

// CommandError intentionally returns a failing subprocess.
func CommandError() error {
	return task.Sh("printf 'intentional command failure\\n' >&2; exit 7")
}

// DependencyError shows dependency failure while a sibling drains.
func DependencyError() error {
	task.Deps(FailingDependency, SlowDependency)
	return nil
}

// FailingDependency fails immediately.
func FailingDependency() error {
	return fmt.Errorf("intentional dependency failure")
}

// SlowDependency stays alive long enough to show graceful drain behavior.
func SlowDependency() error {
	if err := task.Sh("sleep 0.2; printf 'slow sibling finished\\n'"); err != nil {
		return err
	}
	task.Log("slow sibling completed")
	return nil
}
