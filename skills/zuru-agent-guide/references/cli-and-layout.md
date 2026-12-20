# CLI use and project layout

User-side operational notes. Query the binary for the canonical command
inventory instead of memorizing this file:

```sh
zuru --help
zuru --version
```

All operational output is JSONL on stdout. Even `zuru help` is a JSONL event
whose text is in `data.text`.

## Non-obvious invocation rules

- Default input is `./Taskfile.go`; repeat `-f` for helper files.
- Files in one invocation must be in the same directory and package.
- Build tags do not prevent explicitly named files from loading.
- `zuru list` is static discovery; `zuru run` is the execution check. A task
  can appear in `list` and still fail at runtime when a helper file was not
  passed.
- Missing arguments, unknown names, duplicate/unknown params, and conversion
  failures are usage errors with exit status 2.

Prefer repeated `--task-json` for machine-generated invocations:

```sh
zuru run --task-json '{"name":"Deploy","args":["prod",true,3]}'
zuru run --task-json '{"name":"Deploy","params":{"env":"prod","dryRun":true,"replicas":3}}'
```

Named `params` keys are Go parameter names as written in the Taskfile. Use JSON
rather than positional `Task:arg` form when values contain commas, whitespace,
empty strings, arrays, booleans, or integers. `[]string` parameters require
JSON invocation; variadic `...string` accepts trailing positional values.

## Project layout and editor support

Recommended starter shape:

```text
Taskfile.go       //go:build task
go.mod
```

Runtime execution can be module-less, but editor/type-check support cannot.
When editor support matters, make the Taskfile's module require zuru and use Go
tooling with the task tag:

```sh
go test -tags task ./...
GOFLAGS=-tags=task gopls check Taskfile.go
```

Run `zuru doctor` before inventing editor configuration. It checks the
Taskfile, build tag, module, zuru dependency, and named-file smoke test.

## Subdirectory tasks

Run an independent subdirectory task set directly:

```sh
zuru run -f tools/tasks/Taskfile.go Build
```

The working directory is anchored to the Taskfile directory, not the shell's
invocation directory. For root-to-subdirectory delegation, use a recursive zuru
subprocess:

```go
func Sub() error {
    return task.Run("zuru", "run", "-f", "tools/tasks/Taskfile.go", "Build")
}
```

The child zuru JSONL appears to the parent as command output text. It can be
decoded in a second pass, but nested events are not forwarded into the parent
stream as first-class spans.

## Version provenance

Check both version output and how the binary was produced before debugging:
module-installed binaries report the Go module version in `zuru`; source-built
binaries can still report `zuru:"dev"`. When VCS build metadata is available,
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
