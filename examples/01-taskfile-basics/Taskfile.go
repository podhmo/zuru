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

// Tags shows a []string parameter, which requires --task-json.
func Tags(values []string) error {
	task.Log("tags", values)
	return nil
}

// Whoami shows environment input with an empty-default fallback.
func Whoami() error {
	name := task.Env("ZURU_EXAMPLE_NAME")
	if name == "" {
		name = "world"
	}
	task.Log("environment name", name)
	return nil
}

// Join shows variadic string arguments.
func Join(parts ...string) error {
	task.Log("variadic parts", parts)
	return nil
}
