# zuru examples

Executable demos for learning zuru by observing its event stream. They are examples, not the canonical API reference. Use `zuru help --long` and `go doc github.com/podhmo/zuru/task` for the current contracts. The generated HTML site captures human-oriented `ZURU_REPORT_FORMAT=text` output for readability; JSONL remains the canonical machine-readable contract.

## Prerequisites

- the `zuru` binary on `PATH`
- a Go toolchain for building zuru, type-checking the examples, and the examples that invoke `go`/`go test`; zuru itself can execute host-bound Taskfiles without a `go` command
- optional: `jq` for the human-readable event filtering shown below

From this repository you can build a local binary with:

```sh
ZURU_BIN_DIR=$(mktemp -d)
go build -o "$ZURU_BIN_DIR/zuru" ./cmd/zuru
export PATH="$ZURU_BIN_DIR:$PATH"
```

## How to read the demos

Most examples are run from their own directory:

```sh
cd examples/01-taskfile-basics
zuru list
zuru run
```

Operational output is JSONL by default (help is plain text). Useful ad-hoc filters:

```sh
zuru run | jq -r 'select(.type == "log") | .task + ": " + .data.message'
zuru run | jq -r 'select(.type == "run.end") | .data'
zuru run | jq -r 'select(.type == "error") | .data.error.kind + ": " + .data.error.message'
```

## Examples

| Example | Theme | Demonstrates | Main event types |
| --- | --- | --- | --- |
| [01-taskfile-basics](01-taskfile-basics/) | Task discovery and arguments | `Default`, doc comments, typed arguments, `task.Log`, environment input | `task.info`, `task.start/end`, `log`, `script.output` |
| [02-dependencies](02-dependencies/) | Dependency composition | `task.Deps`, `task.SerialDeps`, `task.F`, deduplication, parallel lifecycle | `dep.edge`, `task.skip`, interleaved task events |
| [03-commands-events](03-commands-events/) | Subprocesses and JSONL consumption | `task.Run`, `task.Sh`, `task.Output`, stdout capture, script output | `cmd.start/stdout/stderr/end`, `script.output`, `log` |
| [04-files-dry-run](04-files-dry-run/) | Filesystem effects and dry-run | `os.WriteFile`, `os.MkdirAll`, `task.Target`, `--dry-run`, `--trace-effects` | `effect.start/end`, `log`, `run.end` |
| [05-record-replay-testing](05-record-replay-testing/) | Taskfile testing strategy | tagged pure helper tests, command record/replay, output-dependent control flow | replay `cmd.start`, `log`, `run.end` |
| [06-project-layout](06-project-layout/) | Multi-file and subdirectory layouts | repeated `-f`, helper files, subdirectory Taskfiles, `task.RunIn`, recursive zuru subprocesses | `cmd.stdout` carrying child JSONL, `log` |
| [07-error-taxonomy](07-error-taxonomy/) | Failure diagnosis and recovery | task, command, dependency, exit, cycle, usage errors, failure digest, failure-scoped inspection | `error`, failing `task.end/cmd.end`, terminal `run.end` |
| [08-output-formats](08-output-formats/) | Output modes | JSONL contract, `--format text`, `ZURU_REPORT_FORMAT`, `--quiet`, run-record projections | text rendering, quiet failure diagnostics, terminal `run.end` |

## HTML rendering

The GitHub Pages workflow renders each example README, source file, and curated command capture into a static site. Generate the same site locally with `sh scripts/examples-html.sh` from the repository root. Captured zuru commands run with `ZURU_REPORT_FORMAT=text`, so the pages show the same human-oriented output a local reader would see. Use the JSONL commands in each README when consuming events programmatically.

## Shared conventions

- Taskfiles use `//go:build task`, so normal application builds do not include them.
- Generated files stay inside the example's `out/` directory.
- Every `zuru run` writes a persistent observability record under `.zuru/runs/`; zuru does not automatically delete these records. Treat them as sensitive because command and script output is stored verbatim. When an example says it writes no files, that describes the task behavior apart from this zuru run record.
- Examples avoid network access and secrets.
- Taskfiles are trusted code; these examples are observability demos, not sandboxing demos.
- The examples can be type-checked from the repository root with:

```sh
go test -run '^$' -tags task ./examples/...
```

The pure helper unit test in `05-record-replay-testing` runs with:

```sh
go test -tags task ./examples/05-record-replay-testing
```
