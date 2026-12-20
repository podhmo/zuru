# Commands, filesystem effects, and dry-run

This reference is for Taskfile authors who cross the effect boundary. The main
design rule is that zuru should observe effects as structured events. Prefer
APIs that keep subprocesses and filesystem mutations inside that boundary.

## Choose the subprocess API

| Need | Use | Notes |
| --- | --- | --- |
| Run one executable directly | `task.Run(name, args...)` | preferred default |
| Use shell redirection, pipes, expansion, `&&` | `task.Sh(commandLine)` | powerful but harder to quote and cancel cleanly |
| Override working directory | `task.RunIn(dir, name, args...)` | `dir` is resolved relative to the Taskfile directory |
| Use stdout as a value | `task.Output(name, args...)` | captured stdout is not emitted as external output text |

Prefer `task.Run` over `task.Sh` when no shell feature is required. It avoids
shell quoting bugs and currently has better cancellation behavior for
long-running processes. A shell command that starts grandchildren, such as
`sh -c 'echo start; sleep 30'`, can leave a grandchild holding output pipes
even after zuru receives SIGINT; direct `task.Run("sleep", "30")` is killed
promptly in current builds.

Examples:

```go
func Build() error {
    return task.Run("go", "build", "./...")
}

func Generate() error {
    // Shell use is justified by redirection/pipeline syntax.
    return task.Sh("go run ./cmd/gen > generated.txt")
}

func Version() error {
    out, err := task.Output("git", "rev-parse", "--short", "HEAD")
    if err != nil {
        return err
    }
    task.Log("revision", out)
    return nil
}
```

## Direct `os/exec`

Direct `os/exec` use is observed by zuru for the main task-runner surface. Set
stdio explicitly when output should stream through the event facade:

```go
func Direct() error {
    cmd := exec.Command("echo", "hello")
    cmd.Stdout = os.Stdout
    cmd.Stderr = os.Stderr
    return cmd.Run()
}
```

Do not assume every `exec.Cmd` field/method is implemented. The supported
surface is intentionally narrower than Go's full API; unsupported behavior
should fail loudly rather than silently fall back. For ordinary Taskfiles,
`task.Run`/`task.Sh` are simpler and easier to audit.

## Environment and secrets

`task.Env(name)` reads environment input:

```go
func Deploy() error {
    env := task.Env("DEPLOY_ENV")
    task.Log("deploy", env)
    return nil
}
```

Do not put secrets in command arguments or stdout merely because events are
structured. `cmd.start` records argv/shell lines, and command record fixtures
store stdout/stderr verbatim. Pass secrets through the environment or files and
treat traces as sensitive artifacts.

## Filesystem effects and `task.Target`

Use normal `os` package filesystem operations when they are the clearest Go
expression. zuru observes selected package-level mutators in dry-run and in
`--trace-effects` mode.

`task.Target(target, deps...)` is explicit mtime-based up-to-date detection:

```go
func Build() error {
    fresh, err := task.Target("bin/app", "main.go", "go.mod")
    if err != nil {
        return err
    }
    if fresh {
        task.Log("build is up to date")
        return nil
    }
    return task.Run("go", "build", "-o", "bin/app", ".")
}
```

This is not an automatic output cache. zuru does not hash content or skip a task
merely because its name was run before.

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

The last point is important. This kind of task can take a different branch in
dry-run:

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
in dry-run is a strict unsupported error because a fake returned handle would be
unsound.

Real runs can trace creation of the file at the package-level call, but writes
through the returned handle are not individually traced. Do not treat
`--trace-effects` as a complete filesystem audit.

Use `os.WriteFile` when the whole content is known at once and you want the
clearest dry-run/effect behavior.

## Cancellation-sensitive work

Current practical guidance:

1. Prefer direct `task.Run` for long-lived processes.
2. Avoid unnecessary shell wrappers around long-lived processes.
3. Be careful with parallel fan-out of long-running tasks whose siblings can
   fail; parallel failure semantics are still being fixed.
4. Make expensive commands idempotent and externally inspectable so an
   interrupted run can be understood and retried.

The desired contract is that SIGINT/SIGTERM closes `cmd.end`, `task.end`, and
`run.end` with cancellation status promptly. If a real run does not do that,
treat it as a zuru bug rather than writing shell-level cleanup hacks into every
Taskfile.
