# zuru examples

Executable demos organized by learning goal. They are examples, not the canonical API reference or an exhaustive feature catalog. Use `zuru help --long` and `go doc github.com/podhmo/zuru/task` for the current contracts. The generated HTML site captures human-oriented `ZURU_REPORT_FORMAT=text` output for readability; JSONL remains the canonical machine-readable contract.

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

| Example | Question it answers |
| --- | --- |
| [01-taskfile-basics](01-taskfile-basics/) | How do Go functions become tasks, and how are typed arguments passed? |
| [02-dependencies](02-dependencies/) | How are dependencies composed, ordered, and deduplicated? |
| [03-commands-events](03-commands-events/) | How do I choose `Run`, `Sh`, or `Output`, and observe subprocess output? |
| [04-files-dry-run](04-files-dry-run/) | How are filesystem effects represented in dry-run and traced runs? |
| [05-record-replay-testing](05-record-replay-testing/) | How should pure logic and output-dependent control flow be tested? |
| [06-project-layout](06-project-layout/) | How do file sets and subdirectory boundaries affect composition? |
| [07-error-taxonomy](07-error-taxonomy/) | How do I inspect a failed run and choose retry scope? |
| [08-output-formats](08-output-formats/) | When should I consume realtime stdout versus the stored run record? |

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
