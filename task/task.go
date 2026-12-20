// Package task is the public Taskfile API for zuru.
//
// These declarations are stubs for Go tooling. zuru binds host intrinsics
// under the same import path when it interprets a Taskfile; calling them
// from compiled Go panics.
package task

// Deps runs dependency tasks once, in parallel. When one dependency fails,
// dependencies that already started are still awaited before the first failure
// propagates to the caller.
func Deps(deps ...any) { panic("minigo intrinsic") }

// SerialDeps runs dependency tasks once, in order on the calling goroutine.
func SerialDeps(deps ...any) { panic("minigo intrinsic") }

// F wraps a task function and arguments for use with Deps or SerialDeps.
func F(fn any, args ...any) any { panic("minigo intrinsic") }

// Sh runs a shell command line through `sh -c`.
func Sh(cmd string) error { panic("minigo intrinsic") }

// Run executes a program directly, streaming its output through zuru.
func Run(name string, args ...string) error { panic("minigo intrinsic") }

// RunIn is Run with an explicit working directory.
func RunIn(dir, name string, args ...string) error { panic("minigo intrinsic") }

// Output executes a program and returns stdout trimmed of one trailing newline.
func Output(name string, args ...string) (string, error) { panic("minigo intrinsic") }

// Target reports whether target exists and is not older than any dependency file.
func Target(target string, deps ...string) (bool, error) { panic("minigo intrinsic") }

// Log emits a structured task log event.
func Log(args ...any) { panic("minigo intrinsic") }

// Env reads an environment variable.
func Env(name string) string { panic("minigo intrinsic") }
