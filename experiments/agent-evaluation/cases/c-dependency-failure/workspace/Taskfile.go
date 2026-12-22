//go:build task

package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/podhmo/zuru/task"
)

// Default runs setup and verification.
func Default() error {
	task.SerialDeps(Setup, Verify)
	return nil
}

// Setup writes pipeline configuration.
func Setup() error {
	return os.WriteFile("mode.txt", []byte("bad"), 0644)
}

// Verify checks pipeline configuration.
func Verify() error {
	b, err := os.ReadFile("mode.txt")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(b)) != "ok" {
		return fmt.Errorf("mode is %s", strings.TrimSpace(string(b)))
	}
	task.Log("verify ok")
	return nil
}
