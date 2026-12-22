//go:build task

package main

import (
	"errors"
	"os"

	"github.com/podhmo/zuru/task"
)

// Default runs a successful sibling before a flaky child.
func Default() error {
	task.SerialDeps(SuccessfulSibling, FlakyChild)
	return nil
}

// SuccessfulSibling records a non-idempotent completed side effect.
func SuccessfulSibling() error {
	f, err := os.OpenFile("sibling-count.txt", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString("sibling\n")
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
