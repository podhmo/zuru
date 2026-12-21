# zuru

> **Note:** zuru is under active development. The CLI, event schema, and Taskfile API may still change.

zuru is a JSONL-first task runner that uses minigo to execute real Go code directly as a Taskfile. It is designed so agents can interpret the JSON Lines written to stdout as-is.

## Install

```sh
go install github.com/podhmo/zuru/cmd/zuru@main
```

## Runtime and Go toolchain

A built zuru binary interprets Taskfiles internally, so `zuru list` and `zuru run` do not themselves require a Go compiler or a Go module. The zuru `task` API and host-bound standard-library operations are available without the `go` command. Source-only standard-library packages need a readable GOROOT, and external module source needs local source or an existing module cache. `os` type constructors backed by source-interpreted `io/fs` types, such as `os.PathError` and `os.FileMode`, still need that source; see [minigo#1580](https://github.com/podhmo/minigo/issues/1580). Development tooling such as editors, gopls, `go doc`, and `go test` still requires the Go toolchain.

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

Operational output is JSON Lines (JSONL) by default so agents can consume typed events directly. For interactive use, select the human-oriented text renderer with either the CLI flag or the environment variable:

```sh
zuru run --format text
ZURU_REPORT_FORMAT=text zuru run
```

`--format` accepts `jsonl` or `text`, may appear before or after the command, and overrides `ZURU_REPORT_FORMAT`. Machine consumers should use the default JSONL stream. Text output is a lossy human rendering, so zuru also mirrors the full JSONL event stream to a temporary diagnostic log whenever text format is used. Successful invocations delete that log; failures, usage errors, and cancellations retain it and report `run.end.data.diagnostic_log_path`.

## Quiet execution

For side-effect-only runs where the JSONL event stream is not consumed, use `--quiet` (or `-q`):

```sh
zuru run --quiet Build
```

A successful quiet run prints nothing and deletes its temporary diagnostic log. Failures, usage errors, and cancellations still print only error diagnostics and the terminal status; `run.end.data.diagnostic_log_path` points to the retained full JSONL event stream. Diagnostic log write failures are reported with `diagnostic_log_incomplete` and fail otherwise successful runs. Use the default mode for interactive debugging or realtime machine consumers. Diagnostic logs can contain command/script output verbatim, including secrets. They are observability artifacts, not command replay fixtures; use `--record-commands` / `--replay-commands` for replay.

## Help and version

```sh
zuru --help
zuru help --long
zuru --version
```

`zuru help` and `zuru version` are also available. Help is always plain text. The default help is a compact overview; `zuru help --long` adds the execution model, tracing, composition, runtime, API, tooling, and version details. Version output follows the selected report format: a `version` JSONL event by default, or plain text with `--format text` / `ZURU_REPORT_FORMAT=text`.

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
