//go:build task

package main

import (
	"fmt"

	"github.com/podhmo/zuru/task"
)

// Deploy validates deployment input.
func Deploy(env string, replicas int, dryRun bool) error {
	if replicas != 3 {
		return fmt.Errorf("unexpected replicas %d", replicas)
	}
	task.Log("deploy", env, replicas, dryRun)
	return nil
}
