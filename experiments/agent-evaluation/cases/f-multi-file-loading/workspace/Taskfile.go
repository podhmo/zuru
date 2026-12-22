//go:build task

package main

// Default delegates to helper logic.
func Default() error {
	return Helper()
}
