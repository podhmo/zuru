//go:build task

package main

import (
	"errors"
	"os"

	"github.com/podhmo/zuru/task"
)

// Default delegates through Parent.
func Default() error {
	task.Deps(Parent)
	return nil
}

// Parent prepares shared state and then runs the flaky child.
func Parent() error {
	task.SerialDeps(Prepare, FlakyChild)
	return nil
}

// Prepare appends non-idempotent shared state.
func Prepare() error {
	f, err := os.OpenFile("prepare-count.txt", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString("prepare\n")
	return err
}

// FlakyChild fails only on its first attempt.
func FlakyChild() error {
	if _, err := os.Stat("child-attempts.txt"); os.IsNotExist(err) {
		if err := os.WriteFile("child-attempts.txt", []byte("attempt\n"), 0644); err != nil {
			return err
		}
		return errors.New("child failed once")
	}
	f, err := os.OpenFile("child-attempts.txt", os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString("attempt\n"); err != nil {
		return err
	}
	task.Log("child recovered")
	return nil
}
