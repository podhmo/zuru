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

`zuru init` writes a representative starter `Taskfile.go`. `zuru list`
discovers tasks without executing package initialization; `zuru run` executes `Default` when no task is
named. Operational output is JSON Lines on stdout, including help text. Use
`zuru --help` (or `-h`) for command discovery.

For editor and type-check support, the Taskfile's module must require
`github.com/podhmo/zuru`. Runtime execution can work module-less because zuru
host-binds the `task` package, but gopls/`go doc` cannot resolve imports without
the module dependency. Run `zuru doctor` before inventing editor configuration.

## Choose the use case first

| Use case | First action | Depth reference |
| --- | --- | --- |
| Write or revise a Taskfile | start from `zuru init`, then check `zuru list` | [references/taskfiles.md](references/taskfiles.md) |
| Invoke tasks with arguments | prefer repeated `--task-json` for machine-generated calls | [references/cli-and-layout.md](references/cli-and-layout.md) |
| Compose tasks or dependencies | use `task.Deps`, `task.SerialDeps`, and `task.F` deliberately | [references/taskfiles.md](references/taskfiles.md) |
| Run subprocesses or capture output | choose `Run`, `Sh`, `RunIn`, or `Output` by boundary need | [references/commands-and-effects.md](references/commands-and-effects.md) |
| Use dry-run, file effects, or up-to-date checks | understand what is skipped versus still executed | [references/commands-and-effects.md](references/commands-and-effects.md) |
| Split files or work in subdirectories | keep one directory/package per explicit file set | [references/cli-and-layout.md](references/cli-and-layout.md) |
| Consume zuru output as an agent | parse stdout JSONL and treat `run.end` as the terminal status | [references/events-and-troubleshooting.md](references/events-and-troubleshooting.md) |
| Test command-dependent control flow | record a real command trace, then replay the fixture | [references/events-and-troubleshooting.md](references/events-and-troubleshooting.md) |
| Diagnose a failure | classify usage/load/trap/task/dependency/command/effect/cancelled first | [references/events-and-troubleshooting.md](references/events-and-troubleshooting.md) |

## Common traps

- `zuru list` is static discovery; `zuru run` is the execution check.
- Dry-run can change output-dependent branches because `task.Output` is empty.
- Command replay does not recreate filesystem writes.
- Module-less execution does not provide editor or `go doc` support.
- Taskfiles are trusted code; zuru is not an untrusted-script sandbox.

## Load references on demand

Read only the reference for the current task.

| Reference | Read when |
| --- | --- |
| [references/taskfiles.md](references/taskfiles.md) | task shapes, arguments, dependencies, composition inside a Taskfile |
| [references/commands-and-effects.md](references/commands-and-effects.md) | subprocesses, capture, environment, filesystem effects, dry-run, cancellation-sensitive work |
| [references/cli-and-layout.md](references/cli-and-layout.md) | CLI invocation, file sets, modules, editor tooling, subdirectories |
| [references/events-and-troubleshooting.md](references/events-and-troubleshooting.md) | JSONL consumption, record/replay, error taxonomy, failure triage |

Normative design lives in
[`docs/ja/design.md`](../../docs/ja/design.md). Current unresolved design
questions live in [`docs/ja/open-questions.md`](../../docs/ja/open-questions.md).
If observed behavior differs from either one, record the mismatch instead of
silently treating the guide as normative.
