# 03-commands-events

Learn how subprocess execution appears in the JSONL stream and how `task.Output` differs from streamed command output.

## Run

```sh
zuru run
zuru run Capture
```

`Default` composes four tasks in parallel:

- `Direct` uses `task.Run("go", "version")` without shell syntax.
- `Shell` uses `task.Sh` because it needs redirection.
- `Capture` uses `task.Output` and turns stdout into a control-flow value.
- `OrdinaryOutput` compares `fmt.Println` with `task.Log`.

## Observe

```sh
zuru run | jq -r 'select(.type | test("^cmd\\.")) | [.type, .task, (.data.text // .data.status // (.data.argv | join(" ")))] | @tsv'
zuru run Capture | jq -r 'select(.type == "cmd.start" or .type == "log") | [.type, .data.capture, .data.message] | @tsv'
```

Important points:

- `cmd.stdout` and `cmd.stderr` are separate event types.
- `task.Output` marks `cmd.start.data.capture` as `stdout`; the captured stdout is returned to the Taskfile rather than streamed as `cmd.stdout`.
- `stderr` still streams when `task.Output` is used.
- `fmt.Println` becomes `script.output`; prefer `task.Log` for semantic facts a machine should consume.
- attribution lives in top-level `task`, `span_id`, and `parent_span_id` fields, not only inside `data`.

## Optional failure probe

`FailCommand` intentionally exits with status 7:

```sh
zuru run FailCommand
zuru run FailCommand | jq -r 'select(.type == "error") | .data.error.kind + ": " + .data.error.message'
```

Expected process exit status is 1, and the error kind is `command`.

## Side effects

Apart from zuru's run record, no files are written. `go version`, `printf`, and `sh` must be available.
