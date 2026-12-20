# Writing Taskfiles

Operational writer-side notes. API signatures and detailed API semantics live in
`go doc github.com/podhmo/zuru/task` / pkg.go.dev; do not treat this file as a
second API reference.

## Task shape

The `task` package documentation defines the valid task shape. If an exported
function is missing from `zuru list`, first compare it with that contract.
Remember that methods, generic functions, unsupported parameter types, and
non-`error` result values are not tasks.

Do not use `os.Exit` in composable tasks. zuru preserves its interpreter-process
termination semantics (defers can be skipped and sibling script goroutines can
end), but classifies every requested code, including zero, as `kind:"exit"`
failure and keeps the zuru process exit status normalized to 1. Return `nil` or
an error instead; inspect `requested_exit_code` when diagnosing a task that
still calls it.

Use a doc comment whose first line is the operation summary:

```go
// Build compiles the binary.
func Build() error { ... }
```

The declarations in `github.com/podhmo/zuru/task` are compile-time stubs for
editors and Go tooling. zuru replaces them with host intrinsics at runtime;
compiled Taskfiles must not execute them directly.

## Dependency composition

Use dependencies for work the scheduler should know about. Do not call task
functions directly when you want dedup, graph events, or parallel execution.

```go
// Default runs the standard pipeline.
func Default() error {
    task.Deps(Lint, Build)           // parallel
    task.SerialDeps(Package, Verify) // ordered
    return nil
}

// Compile compiles one target.
func Compile(target string) error {
    return task.Run("go", "build", "./cmd/"+target)
}

// All compiles all targets.
func All() error {
    task.Deps(
        task.F(Compile, "api"),
        task.F(Compile, "worker"),
    )
    return nil
}
```

Direct calls are still acceptable for small helper functions that are not
tasks. Dependency deduplication, cycle errors, and failure behavior are part of
the `Deps` / `SerialDeps` API documentation. When a cycle diagnostic is
verbose, read the innermost `dependency cycle at <name>` first.

## Arguments and invocation shape

Declare typed parameters rather than parsing strings inside the task when the
value is part of the task interface.

Machine-generated invocations should use `--task-json`:

```sh
zuru run --task-json '{"name":"Deploy","args":["prod",true,3]}'
zuru run --task-json '{"name":"Deploy","params":{"env":"prod","dryRun":true,"replicas":3}}'
```

Named `params` keys are Go parameter names as written in the Taskfile. JSON
`args` are positional. Do not use both in one invocation.

Positional CLI form is acceptable for simple human use:

```sh
zuru run 'Deploy:prod,true,3'
```

Use JSON instead when values contain commas, whitespace, empty strings, or when
type fidelity matters. `[]string` parameters require JSON invocation; variadic
`...string` accepts trailing positional values.

## Imports and helper functions

Taskfiles are ordinary Go source interpreted by minigo. You can use helper
functions, package-level state, and normal Go imports subject to minigo's
host/source support boundaries.

When helper declarations are split into another file, pass every file
explicitly:

```sh
zuru run -f Taskfile.go -f task_helpers.go Build
```

Files in one invocation must be in the same directory and package. `zuru list`
uses static discovery and does not prove that runtime references resolve.

## Testing Taskfiles

Split tests by what they exercise. Pure helper logic can use ordinary Go tests
in `taskfile_test.go` or `task_helpers_test.go` with the same `//go:build task`
constraint, then run `go test -tags task ./...`. Do not call `task.Run`,
`task.Output`, `task.Deps`, or other intrinsics from those tests: the public
declarations are compile-time stubs and panic outside zuru. Extract pure logic
into helper functions instead.

Test task execution, dependency composition, and output-dependent branches
through zuru itself. Record/replay fixtures belong under `testdata/zuru/` when
they are stable enough to keep, but they contain captured output verbatim;
review them for secrets before committing. Run `zuru run --replay-commands`
directly in CI or locally rather than hiding zuru startup inside normal unit
tests.

## Output and logging in Taskfiles

Use `task.Log` for semantic progress/facts that an agent should consume as a
structured message:

```go
task.Log("artifact", path)
```

Use `fmt.Println` only for incidental human-ish output. It becomes
`script.output`; writes from the script execution surface carry task/span
attribution, including parallel dependencies. Choose `task.Log` when the
message itself is semantic structured data, not merely for attribution.
