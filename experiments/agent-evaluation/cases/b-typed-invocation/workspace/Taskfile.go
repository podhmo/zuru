//go:build task

package main

import (
	"fmt"

	"github.com/podhmo/zuru/task"
)

// Deploy validates deployment input.
func Deploy(env string, replicas string, dryRun bool) error {
	if replicas != "3" {
		return fmt.Errorf("unexpected replicas %q", replicas)
	}
	task.Log("deploy", env, replicas, dryRun)
	return nil
}
