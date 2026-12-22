# 06-project-layout

Learn how explicit file sets and subdirectory Taskfiles change the composition boundary.

## Multi-file Taskfile

`Default` calls `helperMessage`, which lives in `task_helpers.go`. zuru does not implicitly load sibling files, so pass both files explicitly:

```sh
zuru run -f Taskfile.go -f task_helpers.go
```

For comparison, this incomplete invocation fails at runtime with `undefined: helperMessage`:

```sh
zuru run -f Taskfile.go
```

Static discovery can see `Default`, while execution cannot resolve a helper in an unloaded file.

## Subdirectory execution

Run the independent worker task directly:

```sh
zuru run -f worker/Taskfile.go Build
```

The logged working directory is `worker/`, because zuru anchors execution to the directory containing the selected Taskfile.

## Recursive delegation

The root `Worker` task uses `task.RunIn` to start a child zuru process inside `worker/`:

```sh
zuru run -f Taskfile.go -f task_helpers.go Worker
```

Child JSONL is not merged into the parent event stream. It appears as parent `cmd.stdout` text; use recursive delegation only when the subprocess boundary is intentional.

## Choose the boundary

- same-package helper code: repeat `-f`
- independent subdirectory task set: execute `zuru run -f subdir/Taskfile.go`
- root orchestration across that boundary: recursive zuru subprocess

Cross-directory files are not merged into one interpreted package.

## Side effects

The recursive demo starts another local zuru process. Apart from zuru run records, it writes no files.
