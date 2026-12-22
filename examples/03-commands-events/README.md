# 03-commands-events

Learn how to choose the subprocess boundary and how command output appears in the JSONL stream.

## Run

```sh
zuru run
zuru run Capture
```

`Default` composes three tasks in parallel:

- `Direct` uses `task.Run("go", "version")` without shell syntax.
- `Shell` uses `task.Sh` because it needs redirection.
- `Capture` uses `task.Output` and turns stdout into a control-flow value.

## Observe

```sh
zuru run | jq -r 'select(.type | test("^cmd\\.")) | [.type, .task, (.data.text // .data.status // (.data.argv | join(" ")))] | @tsv'
zuru run Capture | jq -r 'select(.type == "cmd.start" or .type == "log") | [.type, .data.capture, .data.message] | @tsv'
```

Important points:

- `cmd.stdout` and `cmd.stderr` are separate event types.
- `task.Output` marks `cmd.start.data.capture` as `stdout`; the captured stdout is returned to the Taskfile rather than streamed as `cmd.stdout`.
- `stderr` still streams when `task.Output` is used.
- attribution lives in top-level `task`, `span_id`, and `parent_span_id` fields, not only inside `data`.

Failure diagnosis is intentionally not repeated here; use [07-error-taxonomy](../07-error-taxonomy/) when the question is how to inspect or retry a failed run.

## Side effects

Apart from zuru's run record, no files are written. `go version`, `printf`, and `sh` must be available.
