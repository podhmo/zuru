---
name: zuru-agent-guide
description: Use when writing, running, or machine-consuming zuru Taskfiles.
---

# zuru Agent Guide

Use this after zuru has already been chosen as the task runner. The guide is a
use-case router and a practical Taskfile playbook, not a design document.
Query the live binary for command inventory with `zuru help`; query the Go
package surface with `go doc github.com/podhmo/zuru/task` when the Taskfile is
inside a module. Do not rely on memorized implementation details.

This guide is transitional infrastructure. The desired end state is smaller:
people who *use* zuru should only need `zuru -h`, and people who *write*
Taskfiles should only need
[pkg.go.dev](https://pkg.go.dev/github.com/podhmo/zuru/task) or `go doc`.
Until those surfaces are sufficient, keep the missing operational explanations
here. User-side guidance is primarily in `cli-and-layout` and
`events-and-troubleshooting`; writer-side API guidance is primarily in
`taskfiles` and `commands-and-effects`.

## First successful path

In an empty project directory:

```sh
zuru init
zuru list
zuru run
zuru doctor
```

`zuru init` writes a minimal `Taskfile.go`. `zuru list` discovers tasks without
executing package initialization; `zuru run` executes `Default` when no task is
named. Operational output is JSON Lines on stdout, including help text. If
`--help` or `-h` does not work in the binary being used, use the `help`
subcommand instead.

For editor and type-check support, the Taskfile's module must require
`github.com/podhmo/zuru`. Runtime execution can work module-less because zuru
host-binds the `task` package, but gopls/`go doc` cannot resolve imports without
the module dependency. Run `zuru doctor` before inventing editor configuration.

## Choose the use case first

| Use case | First action | Depth reference |
| --- | --- | --- |
| Write or revise a Taskfile | copy the minimal shape below, then check `zuru list` | [references/taskfiles.md](references/taskfiles.md) |
| Invoke tasks with arguments | prefer repeated `--task-json` for machine-generated calls | [references/cli-and-layout.md](references/cli-and-layout.md) |
| Compose tasks or dependencies | use `task.Deps`, `task.SerialDeps`, and `task.F` deliberately | [references/taskfiles.md](references/taskfiles.md) |
| Run subprocesses or capture output | choose `Run`, `Sh`, `RunIn`, or `Output` by boundary need | [references/commands-and-effects.md](references/commands-and-effects.md) |
| Use dry-run, file effects, or up-to-date checks | understand what is skipped versus still executed | [references/commands-and-effects.md](references/commands-and-effects.md) |
| Split files or work in subdirectories | keep one directory/package per explicit file set | [references/cli-and-layout.md](references/cli-and-layout.md) |
| Consume zuru output as an agent | parse stdout JSONL and treat `run.end` as the terminal status | [references/events-and-troubleshooting.md](references/events-and-troubleshooting.md) |
| Test command-dependent control flow | record a real command trace, then replay the fixture | [references/events-and-troubleshooting.md](references/events-and-troubleshooting.md) |
| Diagnose a failure | classify usage/load/trap/task/dependency/command/effect/cancelled first | [references/events-and-troubleshooting.md](references/events-and-troubleshooting.md) |

## Minimal useful Taskfile

```go
//go:build task

package main

import (
    "github.com/podhmo/zuru/task"
)

// Default runs the standard pipeline.
func Default() error {
    task.Deps(Lint, Build)
    return nil
}

// Lint checks the project.
func Lint() error {
    return task.Run("echo", "lint-ok") // use go vet ./... in a real Go project
}

// Build builds the project.
func Build() error {
    return task.Run("echo", "build-ok") // use go build ./... in a real Go project
}

// Deploy deploys one environment.
func Deploy(env string, dryRun bool) error {
    task.Log("deploy", env, "dry-run", dryRun)
    return nil
}
```

The first line of the doc comment appears in `zuru list`. Use comments that
describe the operation, not implementation noise.

## Core rules that prevent common mistakes

1. **Tasks are exported top-level functions.** Valid parameters are currently
   `string`, `bool`, `int`, `[]string`, and trailing `...string`; the result is
   empty or one `error`. Invalid shapes are omitted rather than warned about.
2. **The working directory is the Taskfile directory.** Relative paths in
   commands and file operations are anchored there, not necessarily to the
   caller's shell directory.
3. **`task` functions are zuru intrinsics.** Their Go declarations are stubs
   for tooling and panic if compiled and executed outside zuru.
4. **Use `task.Run` when no shell feature is needed.** Use `task.Sh` only for
   shell syntax. This is especially important for long-running commands because
   direct child processes currently cancel more reliably than shell pipelines
   with grandchildren.
5. **Use `task.Log` for semantic machine-readable messages.** Ordinary
   `fmt.Println` and direct stdio writes become run-level `script.output` and
   may lack task attribution during parallel execution.
6. **Use `--task-json` for machine-generated invocation.** Positional
   `Task:arg1,arg2` is convenient for simple strings, but JSON is the canonical
   form for commas, whitespace, booleans, integers, arrays, and named params.
7. **A passing `list` does not prove a runnable file set.** `list` is static
   discovery. Missing helpers in sibling files appear at runtime unless every
   needed file is passed with repeated `-f`.
8. **Dry-run is not a simulation of return values.** Commands and selected file
   mutations are skipped, but control flow still runs. `task.Output` returns an
   empty string in dry-run, so output-dependent branches can differ from real
   execution.
9. **Replay is not filesystem replay.** Command record/replay reproduces
   stdout, stderr, exit codes, and captured values needed for control flow; it
   does not recreate files written by those commands.
10. **Taskfiles are trusted code.** zuru is not an untrusted-script sandbox.

## Load references on demand

Read only the reference for the current task.

| Reference | Read when |
| --- | --- |
| [references/taskfiles.md](references/taskfiles.md) | task shapes, arguments, dependencies, composition inside a Taskfile |
| [references/commands-and-effects.md](references/commands-and-effects.md) | subprocesses, capture, environment, filesystem effects, dry-run, cancellation-sensitive work |
| [references/cli-and-layout.md](references/cli-and-layout.md) | CLI invocation, file sets, modules, editor tooling, subdirectories |
| [references/events-and-troubleshooting.md](references/events-and-troubleshooting.md) | JSONL consumption, record/replay, error taxonomy, known sharp edges |

Normative design lives in
[`docs/ja/design.md`](../../docs/ja/design.md). Current unresolved design
questions live in [`docs/ja/open-questions.md`](../../docs/ja/open-questions.md).
If observed behavior differs from either one, record the mismatch instead of
silently treating the guide as normative.
