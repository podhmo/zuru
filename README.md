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

The working directory at runtime is the directory containing the Taskfile. When setup rather than task logic is suspect, run `zuru doctor` before changing the Taskfile.

## Output and run records

Operational output is JSON Lines (JSONL) by default so agents can consume typed events directly. For interactive use, select the human-oriented text renderer:

```sh
zuru run --format text
```

Text output is lossy, so machine consumers should use the default JSONL stream. Machine consumers can retrieve the canonical event JSON Schema from the running binary:

```sh
zuru help events > zuru-events.schema.json
```

Each `zuru run` stores the full JSONL event stream in `.zuru/runs/<run_id>.jsonl` under the Taskfile directory, including runs whose stdout is quiet or text-rendered. zuru does not delete these records automatically. They may contain command or script output verbatim, including secrets; zuru creates `.zuru/runs/.gitignore` to keep them out of git by default and writes records with owner-only permissions.

Inspect a stored failure without starting a new run:

```sh
zuru show last --failed
```

After fixing the underlying cause, failed task invocations can be rerun from the record:

```sh
zuru run --rerun-failed last
```

This starts a fresh run rather than restoring dependency completion state or side effects, so inspect the record and choose the retry scope deliberately. Use `--quiet` only for side-effect-only runs where no consumer needs the realtime stream; successful quiet runs print nothing, and failures point at the retained record.

Detailed flags, filtering rules, and output-mode precedence are in `zuru help --long`. Executable examples focus on the realtime-versus-stored decision and failure recovery workflow.

## Help and version

```sh
zuru help
zuru help --long
zuru version
```

Command help is plain text: compact by default, with execution model, tracing, composition, runtime, API, tooling, and version details in `--long`. `zuru help events` is the JSON Schema exception.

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

- [examples](examples/) — executable demos organized by learning goal
- [examples site](https://podhmo.github.io/zuru/) — rendered examples with captured text output
- [run record migration guide](docs/run-record-migration.md) — `diagnostic_log_path` to `run_record_path` migration
- [design.md](docs/ja/design.md) — current requirements and specification
- [decisions.md](docs/ja/decisions.md) — durable design decisions
- [open-questions.md](docs/ja/open-questions.md) — unresolved questions
- [TODO.md](TODO.md) — current work ledger
