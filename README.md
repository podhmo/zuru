# zuru

> **Note:** zuru is under active development. The CLI, event schema, and Taskfile API may still change.

zuru is a JSONL-first task runner that uses minigo to execute real Go code directly as a Taskfile. It is designed so agents can interpret the JSON Lines written to stdout as-is.

## Install

```sh
go install github.com/podhmo/zuru/cmd/zuru@main
```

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

`--format` overrides `ZURU_REPORT_FORMAT` and may appear before or after the command. Text output is lossy, so machine consumers should use the default JSONL stream. For `zuru run`, JSONL, text, and quiet stdout are projections of the same full event stream stored in the run record.

Machine consumers can retrieve the canonical event JSON Schema from the running binary:

```sh
zuru help events > zuru-events.schema.json
```

`zuru list` also emits additive `task.info.data.params_schema` metadata for named `--task-json` parameters. Unnamed parameters and duplicate blank `_` or implementation parameter names are normalized to unique `argN`-style machine names shared by the runner and schema; a single `_` remains usable as `_`.

## Run records

Each `zuru run` stores the full JSONL event stream in `.zuru/runs/<run_id>.jsonl` under the Taskfile directory, including runs whose stdout is quiet or text-rendered. The terminal `run.end` event includes `run_record_path` and, for failed tasks or commands, a compact `failure_digest` with span ids and stderr tails. Records persist after successful runs and may contain command or script output verbatim, including secrets. zuru creates `.zuru/runs/.gitignore` to keep them out of git by default; records are written with owner-only permissions.

Query a stored run without starting a new one:

```sh
zuru show last --failed
zuru show -f subdir/Taskfile.go run-0123456789abcdef --task Build
```

Without filters, `zuru show` writes the stored events in their original order. `--task` selects every invocation of that task and its descendant spans; `--failed` selects failure spans from `failure_digest` and their descendant output. When no task or command span failed, `zuru show last --failed` prints nothing. `--format text` renders the same selection lossily for humans.

Rerun the outermost failed task invocations from a stored run, with their typed arguments restored:

```sh
zuru run --rerun-failed last
```

`--rerun-failed` cannot be combined with explicit task selection. Without `-f`, it reuses the file set recorded in the source run; explicit `-f` overrides that file set. It starts a fresh run rather than replaying dependency completion state, so dependencies needed by a selected task may run again.

## Quiet execution

For side-effect-only runs where the realtime JSONL event stream is not consumed, use `--quiet` (or `-q`):

```sh
zuru run --quiet Build
```

A successful quiet run prints nothing. Failures print only error diagnostics and the terminal status, with a path to the retained full JSONL run record for `zuru show`. Run records may contain command output verbatim, including secrets. Use the default mode for interactive debugging or realtime machine consumers.

## Help and version

```sh
zuru help
zuru help --long
zuru version
```

Help is always plain text: compact by default, with execution model, tracing, composition, runtime, API, tooling, and version details in `--long`. Version output follows the selected report format.

## Taskfile API

Taskfiles import `github.com/podhmo/zuru/task`. Check the exact API signatures with:

```sh
go doc github.com/podhmo/zuru/task
```

For editors and `go doc` to resolve types, the Go module containing the Taskfile must require `github.com/podhmo/zuru`. `zuru doctor` diagnoses the module, build tag, and dependency state.

## Development

This repository dogfoods zuru through its root `Taskfile.go`. While zuru is still built from source, invoke it through `go run`:

```sh
go run ./cmd/zuru list
go run ./cmd/zuru run          # Test, Experiments, and Examples
go run ./cmd/zuru run Test
go run ./cmd/zuru run Examples
go run ./cmd/zuru run Experiments
go run ./cmd/zuru run Release:v0.0.0-dev
```

`Test` runs the root Go tests, `Experiments` compiles every experiment module, and `Examples` regenerates and validates the examples site. `Release` runs validation and writes a current-platform binary to `dist/zuru`; distribution and linking policy are separate open questions.

## Documents

- [examples](examples/) — executable demos for core Taskfile and JSONL event features
- [examples site](https://podhmo.github.io/zuru/) — rendered examples with captured text output
- [run record migration guide](docs/run-record-migration.md) — `diagnostic_log_path` to `run_record_path` migration
- [design.md](docs/ja/design.md) — current requirements and specification
- [decisions.md](docs/ja/decisions.md) — durable design decisions
- [open-questions.md](docs/ja/open-questions.md) — unresolved questions
- [TODO.md](TODO.md) — current work ledger
