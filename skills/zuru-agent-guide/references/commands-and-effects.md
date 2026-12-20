# Commands, filesystem effects, and dry-run

Operational notes for Taskfiles that cross zuru's effect boundary. Exact API
signatures live in `go doc github.com/podhmo/zuru/task`; this file covers the
observability consequences.

## Choose the subprocess API

Choose between `task.Run`, `task.Sh`, `task.RunIn`, and `task.Output` with
`go doc github.com/podhmo/zuru/task`; their working-directory, streaming, and
capture contracts are part of the writer API.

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

The last point can change output-dependent branches. That is a contract
consequence, not a dry-run failure; use command record/replay when the branch
needs a control-flow fixture.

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
