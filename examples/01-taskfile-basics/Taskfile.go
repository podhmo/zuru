//go:build task

package main

import (
	"fmt"

	"github.com/podhmo/zuru/task"
)

// Default runs the smallest observable task.
func Default() error {
	task.Log("hello from zuru")
	fmt.Println("incidental human-oriented output")
	return nil
}

// Greet shows typed positional and JSON arguments.
func Greet(name string, count int, excited bool) error {
	punctuation := "."
	if excited {
		punctuation = "!"
	}
	for i := 0; i < count; i++ {
		task.Log("hello", name+punctuation)
	}
	return nil
}
