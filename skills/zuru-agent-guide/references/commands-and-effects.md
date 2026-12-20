# Commands, filesystem effects, and dry-run

Operational notes for Taskfiles that cross zuru's effect boundary. Exact API
signatures live in `go doc github.com/podhmo/zuru/task`; this file covers the
observability consequences.

## Choose the subprocess API

| Need | Use | Operational consequence |
| --- | --- | --- |
| Run one executable directly | `task.Run` | preferred default; easiest to audit |
| Use shell redirection, pipes, expansion, `&&` | `task.Sh` | powerful, but shell quoting needs care |
| Override working directory | `task.RunIn` | relative `dir` starts at the Taskfile directory |
| Use stdout as a value | `task.Output` | stdout is captured for the return value, not streamed as output text |

zuru starts commands in their own process group on Unix so cancellation reaches
ordinary shell children and grandchildren promptly.

## Direct `os/exec`

Direct `os/exec` use is observed only through zuru's supported host-binding
surface. Set stdio explicitly when output should stream through the event
facade. Do not assume every `exec.Cmd` field or method is implemented;
unsupported behavior should fail loudly rather than silently fall back. For
ordinary Taskfiles, `task.Run` / `task.Sh` are simpler and easier to audit.

## Environment and secrets

`task.Env(name)` reads environment input. Do not put secrets in command
arguments or stdout merely because events are structured: `cmd.start` records
argv/shell lines, and command record fixtures store stdout/stderr verbatim.
Pass secrets through the environment or files and treat traces as sensitive
artifacts.

## Filesystem effects and `task.Target`

Use normal `os` package filesystem operations when they are the clearest Go
expression. zuru observes selected package-level mutators in dry-run and in
`--trace-effects` mode.

`task.Target(target, deps...)` is explicit mtime-based up-to-date detection,
not an automatic output cache. zuru does not hash content or skip a task merely
because its name was run before.

## Dry-run semantics

Run dry-run exactly like a real run:

```sh
zuru run --dry-run Build
```

Interpretation rules:

- `cmd.start.dry_run=true` means the subprocess was planned
- `cmd.end.status="skipped"` means it was not executed
- selected filesystem mutations emit `effect.start` / `effect.end`
- reads, control flow, dependency scheduling, and `task.Target` still execute
- `task.Output` returns an empty string because the command did not run

The last point can change output-dependent branches:

```go
out, _ := task.Output("git", "rev-parse", "HEAD")
if out == "" {
    // Always taken in dry-run.
}
```

That is a contract consequence, not a dry-run failure. If the branch matters,
use command record/replay for a control-flow fixture instead of expecting
dry-run to invent values.

## Returned-handle coverage boundary

Package-level calls such as `os.WriteFile` and `os.MkdirAll` are easier for
zuru to model than APIs returning file handles. In current builds, `os.Create`
in dry-run is a strict unsupported error because a fake returned handle would
be unsound.

Real runs can trace creation of the file at the package-level call, but writes
through the returned handle are not individually traced. Do not treat
`--trace-effects` as a complete filesystem audit. Use `os.WriteFile` when the
whole content is known at once and you want the clearest dry-run/effect
behavior.

## Cancellation-sensitive work

Prefer direct `task.Run` for long-lived processes when no shell feature is
needed. Make expensive commands idempotent and externally inspectable so an
interrupted run can be understood and retried.

The desired contract is that SIGINT/SIGTERM closes `cmd.end`, `task.end`, and
`run.end` with cancellation status promptly. If a real run does not do that,
treat it as a zuru bug rather than writing shell-level cleanup hacks into every
Taskfile.
