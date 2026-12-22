// Package task is the public Taskfile API for zuru.
//
// These declarations are compile-time stubs for Go tooling. zuru binds host
// intrinsics under the same import path when it interprets a Taskfile; calling
// them from compiled Go panics.
//
// A task is an exported top-level function whose parameters use only string,
// bool, int, []string, or a final variadic ...string parameter, and whose
// result is either empty or one error. Unsupported exported functions are not
// tasks and are omitted from zuru list. Give each task a doc comment whose
// first line summarizes the operation.
//
// # Process termination
//
// Do not call os.Exit in composable tasks. zuru preserves interpreter-process
// termination semantics, so defers can be skipped and sibling script goroutines
// can end. Every requested code, including zero, is classified as an exit-kind
// failure and zuru's own process exit status stays normalized to 1. Return nil
// or an error instead.
//
// # Subprocess cancellation
//
// Commands started through Run, RunIn, Output, and Sh use their own process
// group on Unix, so cancellation reaches ordinary shell children and
// grandchildren promptly.
//
// # Dry-run and command replay
//
// Dry-run does not execute commands or selected filesystem mutations. Output
// returns an empty string because the command did not run, so control flow
// that depends on Output can differ from a real run. Use command record/replay
// when a test needs stable captured output.
//
// Replay does not execute the command. It returns the recorded stdout,
// stderr, and exit code for control flow, but it does not reproduce filesystem
// or other external side effects of the original subprocess. By contrast,
// zuru run --rerun-failed executes the current Taskfile again, so command and
// filesystem side effects can recur.
//
// # Testing Taskfiles
//
// Compiled Go tests see these declarations as stubs, so they must not invoke
// task functions that use zuru intrinsics. Put pure helper unit tests in
// taskfile_test.go or task_helpers_test.go with //go:build task and run them
// with `go test -tags task ./...`. Test task execution, dependency
// composition, and output-dependent branches through zuru record/replay
// instead. Stable fixtures belong under testdata/zuru after secret review;
// run zuru replay directly rather than hiding zuru startup inside ordinary
// unit tests.
package task

// Deps runs dependency tasks once, in parallel.
//
// Dependencies are deduplicated within one zuru invocation. Pass task
// functions directly when they take no arguments, or use F to bind arguments.
// Dependency cycles are errors. When one dependency fails, dependencies that
// already started are still awaited before the first failure propagates to the
// caller.
func Deps(deps ...any) { panic("minigo intrinsic") }

// SerialDeps runs dependency tasks once, in order on the calling goroutine.
//
// SerialDeps shares dependency deduplication state with Deps. If a dependency
// fails, later dependencies in the same SerialDeps call are not started.
func SerialDeps(deps ...any) { panic("minigo intrinsic") }

// F wraps a task function and arguments for use with Deps or SerialDeps.
//
// The function identity and bound arguments form the dependency deduplication
// key. F only constructs a dependency invocation; it does not run fn by
// itself.
func F(fn any, args ...any) any { panic("minigo intrinsic") }

// Sh runs a shell command line through `sh -c`.
//
// stdout and stderr are streamed as zuru command events. Prefer Run when no
// shell expansion, redirection, pipeline, or other shell syntax is needed.
func Sh(cmd string) error { panic("minigo intrinsic") }

// Run executes a program directly, streaming stdout and stderr through zuru.
//
// The default working directory is the Taskfile directory.
func Run(name string, args ...string) error { panic("minigo intrinsic") }

// RunIn is Run with an explicit working directory.
//
// A relative dir is resolved from the Taskfile directory.
func RunIn(dir, name string, args ...string) error { panic("minigo intrinsic") }

// Output executes a program and returns stdout trimmed of one trailing newline.
//
// stdout is captured for the return value rather than streamed as output;
// stderr is still streamed through zuru. Use Run when stdout is progress
// output rather than a value needed for control flow. In dry-run Output
// returns an empty string because the command did not run.
func Output(name string, args ...string) (string, error) { panic("minigo intrinsic") }

// Target reports whether target exists and is not older than any dependency file.
//
// Relative paths are resolved from the Taskfile directory. Missing target or
// any newer dependency makes Target return false. Target is an explicit
// mtime check, not an automatic output cache; zuru does not hash content or
// skip a task merely because its name was run before.
func Target(target string, deps ...string) (bool, error) { panic("minigo intrinsic") }

// Log emits a structured task log event.
//
// Arguments are joined with spaces using zuru's runtime value formatting. Use
// Log for semantic facts an agent should consume; use fmt.Print-style output
// only for incidental human-oriented text. Script execution output carries
// task/span attribution when zuru knows it.
func Log(args ...any) { panic("minigo intrinsic") }

// Env reads an environment variable.
//
// Env returns an empty string when the variable is not set.
func Env(name string) string { panic("minigo intrinsic") }
