# 06-project-layout

Learn how explicit file sets and subdirectory Taskfiles behave.

## Multi-file Taskfile

`Default` calls `helperMessage`, which lives in `task_helpers.go`. zuru does not implicitly load sibling files, so pass both files explicitly:

```sh
zuru run -f Taskfile.go -f task_helpers.go
```

For comparison, this incomplete invocation fails at runtime with `undefined: helperMessage`:

```sh
zuru run -f Taskfile.go
```

The failure is useful diagnostics practice: static discovery can see `Default`, while execution cannot resolve a helper in an unloaded file.

## Subdirectory direct execution

Run the independent worker task directly:

```sh
zuru run -f worker/Taskfile.go Build
```

The logged working directory is `worker/`, because zuru anchors execution to the directory containing the selected Taskfile.

## Recursive delegation

The root `Worker` task delegates through a child zuru subprocess:

```sh
zuru run -f Taskfile.go -f task_helpers.go Worker
zuru run -f Taskfile.go -f task_helpers.go WorkerIn
```

`Worker` names `worker/Taskfile.go` from the parent directory. `WorkerIn` instead uses `task.RunIn` to start the child process inside `worker/` and names the child file as `Taskfile.go`.

This requires `zuru` to be on `PATH`. The child invocations pass `--format jsonl` explicitly so nested output remains machine-readable even when the parent uses text output. The child JSONL is not merged into the parent event stream. It appears as parent `cmd.stdout` text and can be decoded in a second pass:

```sh
zuru run -f Taskfile.go -f task_helpers.go Worker |
  jq -r 'select(.type == "cmd.stdout") | .data.text | fromjson? | select(.type == "log") | .data.message'
```

## When to use which boundary

- same package helper code: repeat `-f`
- reusable non-task logic: use ordinary Go packages/imports where minigo support allows
- independent subdirectory task set: execute `zuru run -f subdir/Taskfile.go`
- root orchestration across that boundary: recursive zuru subprocess

Cross-directory files are not merged into one interpreted package.

## Side effects

The recursive demo starts another local zuru process. Apart from zuru run records, it writes no files.
