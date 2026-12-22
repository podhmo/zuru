# 07-error-taxonomy

Learn how error classification helps inspect a failed run and choose retry scope. This example uses command and dependency failures because they lead to different diagnosis.

## Direct command failure

```sh
zuru run CommandError
zuru show last --failed
```

`zuru run CommandError` is expected to exit with status 1. `zuru show last --failed` reads the stored run instead of starting another run. `run.end.data.failure_digest` points at failed task/command spans and carries short stderr tails.

Use `zuru show` output for classification or filtering rather than re-running the same probe only to observe it again.

## Dependency failure

```sh
zuru run DependencyError
zuru show last --failed
```

`FailingDependency` fails immediately, but `SlowDependency` is still awaited. Use `task`, `span_id`, and `parent_span_id` to distinguish the first cause from downstream dependency errors.

## Choose retry scope

After fixing the underlying cause:

```sh
zuru run --rerun-failed last
```

This reruns outermost failed task invocations with typed arguments and the recorded file set restored. It starts a fresh run and does not restore dependency completion state or side effects. When preparation or successful siblings are non-idempotent, inspect the run first and consider whether an explicit narrower task invocation is safer.

For task-returned errors, cycles, usage errors, `panic`, and `exit`, use the same order: classify `error.kind`, inspect the stored failure spans, then choose retry scope.

## Side effects

The probes execute only local `sh`/`sleep` commands. Apart from zuru run records, they write no files.
