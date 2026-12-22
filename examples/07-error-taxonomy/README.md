# 07-error-taxonomy

Intentional failure demos for learning zuru's structured error classification. Run probes one at a time; these tasks are expected to fail.

## Probes

```sh
zuru run TaskError
zuru run CommandError
zuru run DependencyError
zuru run ExitError
zuru run CycleA
zuru run MissingTask
```

Expected broad results:

| Probe | `error.kind` | zuru exit status | What it shows |
| --- | --- | ---: | --- |
| `TaskError` | `task` | 1 | task body returned an error |
| `CommandError` | `command` | 1 | subprocess exited with status 7 |
| `DependencyError` | `dependency` | 1 | dependency failure propagates after started siblings drain |
| `ExitError` | `exit` | 1 | script `os.Exit` is normalized as a task failure |
| `CycleA` | `dependency` | 1 | dependency cycle detection |
| `MissingTask` | `usage` | 2 | task selection/invocation mistake |

## Read the error objects

```sh
zuru run CommandError |
  jq -r 'select(.type == "error") | .data.error.kind + ": " + .data.error.message'
```

The terminal event is always the machine-readable completion point:

```sh
zuru run CommandError |
  jq -r 'select(.type == "run.end") | [.data.status, (.data.exit_code | tostring)] | @tsv'
```

Inspect lifecycle closure for dependency failure:

```sh
zuru run DependencyError |
  jq -r 'select(.type == "task.start" or .type == "task.end" or .type == "cmd.end" or .type == "error") | [.type, .task, (.data.status // .data.error.kind // "")] | @tsv'
```

`FailingDependency` fails immediately, but `SlowDependency` is still awaited. Its `cmd.end` and `task.end` should be present before the caller's dependency error and terminal `run.end`.

## Diagnostic order

1. classify `error.kind`
2. read the innermost/cause message
3. inspect the owning task and span fields
4. inspect command stderr/exit code for `command` errors
5. inspect the first failing dependency for `dependency` errors

## Inspect the failure record

After a failing probe, inspect the stored run instead of rerunning blindly:

```sh
zuru run CommandError
zuru show last --failed
```

`run.end.data.failure_digest` points at failed task/command spans and carries short stderr tails. `zuru show last --failed` uses that digest to select failure spans and descendant output without starting a new run.

After fixing the underlying cause, `zuru run --rerun-failed last` reruns outermost failed task invocations with typed arguments restored. It does not restore dependency completion state or side effects, so it is not automatically the narrowest safe retry. When preparation or successful siblings are non-idempotent, use the run record to choose the retry scope; an explicit narrower task invocation can be safer than rerunning the whole pipeline.

## Side effects

The probes execute only local `sh`/`sleep` commands. Apart from zuru run records, they write no files.
