//go:build task

package main

import (
	"fmt"
	"os"

	"github.com/podhmo/zuru/task"
)

// Default prepares idempotent state and then fails in the parent itself once.
func Default() error {
	task.SerialDeps(Prepare)
	return parentStep()
}

// Prepare has an idempotent side effect.
func Prepare() error {
	return os.WriteFile("prepare-state.txt", []byte("prepared"), 0644)
}

func parentStep() error {
	attempts := 1
	if b, err := os.ReadFile("parent-attempts.txt"); err == nil {
		for _, c := range string(b) {
			if c == '\n' {
				attempts++
			}
		}
	}
	f, err := os.OpenFile("parent-attempts.txt", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString("attempt\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if attempts == 1 {
		return fmt.Errorf("parent failed once")
	}
	task.Log("parent recovered")
	return nil
}
