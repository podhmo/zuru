# 02-dependencies

Learn how zuru composes tasks with `task.Deps`, `task.SerialDeps`, and `task.F`.

## Run

```sh
zuru run
zuru run Serial
zuru run Dedup
```

## Observe

`Default` runs three parameterized `Work` invocations in parallel:

```sh
zuru run | jq -r 'select(.type == "dep.edge" or .type == "task.start" or .type == "task.end") | [.type, .task, (.data.dependency_task // .data.status // "")] | @tsv'
```

Important points:

- `task.F(Work, "api")` binds arguments without invoking `Work` immediately.
- `dep.edge` describes the graph edge before execution.
- parallel event order is scheduling order, not a semantic order; use `task`, `span_id`, and `parent_span_id` to reconstruct causality.
- `Serial` runs its dependencies in the written order.
- `Dedup` requests `Shared` twice in one invocation. The first request runs it and the repeated request emits `task.skip`.

## Side effects

The parallel demo executes `sh -c 'sleep 0.1'` through `task.Sh`. Apart from zuru's run record, it writes no files.

## Non-goal

This example keeps dependency failure semantics small. Intentional failures, sibling drain behavior, and retry scope are in [07-error-taxonomy](../07-error-taxonomy/).
