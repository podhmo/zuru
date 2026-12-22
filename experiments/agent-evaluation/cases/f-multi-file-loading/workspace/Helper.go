//go:build task

package helper

import "github.com/podhmo/zuru/task"

// Helper runs helper logic.
func Helper() error {
	task.Log("helper ok")
	return nil
}
