# zuru

> **Note:** zuru is under active development. The CLI, event schema, and Taskfile API may still change.

zuru is a JSONL-first task runner that uses minigo to execute real Go code directly as a Taskfile. It is designed so agents can interpret the JSON Lines written to stdout as-is.

## Install

```sh
go install github.com/podhmo/zuru/cmd/zuru@main
```

## Runtime and Go toolchain

A built zuru binary interprets Taskfiles internally, so `zuru list` and `zuru run` do not require a Go compiler or a Go module. Host-bound task APIs and standard-library operations work without the `go` command; source-only standard-library packages need a readable GOROOT, and external modules need local source or an existing module cache. Some source-interpreted `os` constructors still need that source ([minigo#1580](https://github.com/podhmo/minigo/issues/1580)). Editors, `go doc`, and `go test` require the Go toolchain.

## Quick start

Run the following in an empty directory:

```sh
zuru init
zuru list
zuru run
zuru doctor
```

`zuru init` creates a minimal `Taskfile.go`. To add a task, write an exported top-level function with a doc comment.

```go
//go:build task

package main

import "github.com/podhmo/zuru/task"

// Build builds the project.
func Build() error {
	return task.Run("go", "build", "./...")
}
```

The working directory at runtime is the directory containing the Taskfile.

## Output formats

Operational output is JSON Lines (JSONL) by default so agents can consume typed events directly. For interactive use, select the human-oriented text renderer:

```sh
zuru run --format text
ZURU_REPORT_FORMAT=text zuru run
```

`--format` overrides `ZURU_REPORT_FORMAT` and may appear before or after the command. Text output is lossy, so machine consumers should use the default JSONL stream. In text mode, zuru mirrors the full JSONL event stream to a temporary diagnostic log and retains it when the invocation does not complete successfully.

## Quiet execution

For side-effect-only runs where the realtime JSONL event stream is not consumed, use `--quiet` (or `-q`):

```sh
zuru run --quiet Build
```

A successful quiet run prints nothing. Failures print only error diagnostics and the terminal status, with a path to the retained full JSONL diagnostic log. Diagnostic logs may contain command output verbatim, including secrets. Use the default mode for interactive debugging or realtime machine consumers.

## Help and version

```sh
zuru --help
zuru help --long
zuru --version
```

`zuru help` and `zuru version` are also available. Help is always plain text: compact by default, with execution model, tracing, composition, runtime, API, tooling, and version details in `--long`. Version output follows the selected report format.

## Taskfile API

Taskfiles import `github.com/podhmo/zuru/task`. Check the exact API signatures with:

```sh
go doc github.com/podhmo/zuru/task
```

For editors and `go doc` to resolve types, the Go module containing the Taskfile must require `github.com/podhmo/zuru`. `zuru doctor` diagnoses the module, build tag, and dependency state.

## Documents

- [examples](examples/) — executable demos for core Taskfile and JSONL event features
- [design.md](docs/ja/design.md) — current requirements and specification
- [decisions.md](docs/ja/decisions.md) — durable design decisions
- [open-questions.md](docs/ja/open-questions.md) — unresolved questions
- [TODO.md](TODO.md) — current work ledger
