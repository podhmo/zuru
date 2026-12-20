# Writing Taskfiles

This is the writer-side reference. It is intentionally transitional: the
long-term source of API facts should be pkg.go.dev and `go doc
github.com/podhmo/zuru/task`. Until that path is sufficient for a bare-binary
user, keep the operational explanations here.

## Task shape contract

A task is an exported top-level function in an explicitly loaded Taskfile.

Valid result forms:

```go
func Build()
func Build() error
```

Valid parameter types:

```go
func Deploy(env string)
func Deploy(env string, dryRun bool, replicas int)
func Files(paths []string)
func Tags(tags ...string) // only as the final parameter
```

Not tasks:

- unexported functions
- methods
- generic functions
- functions with unsupported parameter types
- functions returning values other than a single `error`

Unsupported exported functions are silently omitted from `zuru list`. When a
function you expected is missing, first compare its shape with this contract.

Use a doc comment whose first line is the operation summary:

```go
// Build compiles the binary.
func Build() error { ... }
```

## Dependency composition

Use dependencies for work the scheduler should know about. Do not call task
functions directly when you want dedup, graph events, or parallel execution.

```go
// Default runs the standard pipeline.
func Default() error {
    task.Deps(Lint, Build)          // parallel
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

Meaning:

- `task.Deps(...)`: schedule dependencies in parallel
- `task.SerialDeps(...)`: run dependencies in order
- `task.F(fn, args...)`: dependency invocation with arguments

Duplicate dependency invocations are deduplicated. Cycles are errors, but the
current diagnostic can be verbose; read the innermost `dependency cycle at
<name>` first.

Current robustness caveat: if one parallel dependency fails, sibling lifecycle
handling is still a design/implementation sharp edge. For long-running or
cleanup-sensitive work, prefer serial dependencies until cancellation/failure
semantics are fixed, or make child commands idempotent and externally visible.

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
type fidelity matters in downstream event analysis.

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

## Public `task` API quick reference

Exact signatures come from `go doc github.com/podhmo/zuru/task`. Use this table
to choose the right API, not as a replacement for the package documentation.

| API | Use when |
| --- | --- |
| `Deps` / `SerialDeps` | task composition should be visible to the scheduler |
| `F` | a dependency needs arguments |
| `Run` | execute one program directly and stream output |
| `Sh` | shell expansion, redirection, pipelines, or `&&` are required |
| `RunIn` | the subprocess needs a different working directory |
| `Output` | stdout is needed as a value for control flow |
| `Target` | explicit mtime-based up-to-date checking is enough |
| `Log` | emit a semantic task-attributed log event |
| `Env` | read an environment variable as task input |

Do not call task functions directly merely because they are Go functions when
you need scheduler behavior:

```go
// Usually wrong inside a composed pipeline:
Lint()
Build()

// Usually right:
task.Deps(Lint, Build)
```

Direct calls are still acceptable for small helper functions that are not tasks.

## Output and logging in Taskfiles

Use `task.Log` for semantic progress/facts that an agent should attribute to a
task:

```go
task.Log("artifact", path)
```

Use `fmt.Println` only for incidental human-ish output. It becomes run-level
`script.output`; attribution can be missing in parallel execution. Builtin
`print`/`println` may bypass zuru's JSONL stream in current builds, so do not
use them in Taskfiles.

Current formatting caveat: slices passed to logging or formatting can expose an
interpreter internal representation instead of a clean Go-like slice. Until
that is fixed, format important slices explicitly or join them before logging.

## Taskfile compile-time role

`github.com/podhmo/zuru/task` declarations are stubs. They exist so editors and
Go tooling can type-check the file. zuru replaces them with host intrinsics at
runtime. Do not compile a Taskfile into an application and expect those
functions to execute subprocesses or dependencies.
