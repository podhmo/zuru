# CLI use and project layout

This is the user-side reference for invoking zuru and placing Taskfiles. It is
transitional documentation: the desired end state is that `zuru -h` alone is
enough for command discovery. Until the binary embeds that onboarding well,
use this reference for the non-obvious parts.

## Command shape

Query the actual binary first:

```sh
zuru help
zuru version
```

Current builds may treat `--help`, `-h`, and `--version` as unknown commands.
Use the subcommands `help` and `version` instead.

Typical operations:

```sh
zuru init
zuru doctor
zuru list
zuru run
zuru run Build
zuru run Lint Build
zuru run --dry-run Build
zuru run --trace-effects Build
```

All operational output is JSONL on stdout. `zuru help` is also a JSONL event
whose help text is in `data.text`.

## File selection

Default input is `./Taskfile.go`:

```sh
zuru list
zuru run Build
```

Use repeated `-f` for split task files:

```sh
zuru list -f Taskfile.go -f task_helpers.go
zuru run -f Taskfile.go -f task_helpers.go Build
```

Rules:

- all files in one invocation must be in the same directory and package
- build tags do not prevent explicitly named files from loading
- `list` and `run` use the same file set
- `list` is static discovery; `run` is the execution check

A file can therefore appear in `list` while `run` later fails with an undefined
helper because the helper's file was not passed.

## Invoking tasks with arguments

Simple positional form:

```sh
zuru run 'Deploy:prod,true,3'
```

Canonical structured form:

```sh
zuru run --task-json '{"name":"Deploy","args":["prod",true,3]}'
zuru run --task-json '{"name":"Deploy","params":{"env":"prod","dryRun":true,"replicas":3}}'
```

Use structured form for machine-generated calls and for values containing
commas, whitespace, empty strings, arrays, booleans, or integers. Repeat
`--task-json` to run multiple tasks in order.

Missing arguments, unknown names, duplicate/unknown params, and conversion
failures are usage errors with exit status 2.

## Project layout and editor support

Recommended starter shape:

```text
Taskfile.go       //go:build task
go.mod
```

The build tag keeps task code out of normal application builds:

```go
//go:build task

package main
```

Runtime execution can be module-less, but editor/type-check support cannot.
When editor support matters, make the Taskfile's module require zuru and use
Go tooling with the task tag:

```sh
go test -tags task ./...
# or
GOFLAGS=-tags=task gopls check Taskfile.go
```

`zuru doctor` is the first diagnostic step. It checks the Taskfile, build tag,
module, zuru dependency, and named-file smoke test. Do not copy editor settings
from another repository before reading doctor output.

## Subdirectory tasks

Run an independent subdirectory task set directly:

```sh
zuru run -f tools/tasks/Taskfile.go Build
```

The working directory is anchored to the Taskfile directory. Relative paths in
that Taskfile therefore refer to `tools/tasks`, not to the shell's invocation
directory.

For root-to-subdirectory delegation, use a recursive zuru subprocess:

```go
func Sub() error {
    return task.Run("zuru", "run", "-f", "tools/tasks/Taskfile.go", "Build")
}
```

The child zuru JSONL appears to the parent as command output text. It can be
decoded in a second pass, but nested events are not forwarded into the parent
stream as first-class spans.

## Install/version provenance

Check both version output and how the binary was produced before debugging:

```sh
zuru version
```

Module-installed binaries report the Go module version in `zuru`. Source-built
binaries can still report `zuru:"dev"`; when VCS build metadata is available,
`zuru_revision` and related fields identify the source checkout. If those
fields are absent, record the source commit or binary hash when reporting or
reproducing a bug.

## Reading output as a human

zuru intentionally does not provide a human renderer in the main command. For
ad-hoc shell use, pipe through JSON tooling:

```sh
zuru list | jq -r 'select(.type=="task.info") | [.data.name,.data.doc] | @tsv'
zuru run Build | jq -r 'select(.type=="run.end")'
```

Agents should consume the JSONL directly rather than scraping a rendered form.
