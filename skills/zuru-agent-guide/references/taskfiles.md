# Writing Taskfiles

Operational writer-side notes. API signatures, valid task shape, dependency
semantics, and the test-layout contract live in
`go doc github.com/podhmo/zuru/task` / pkg.go.dev. Do not treat this file as a
second API reference; use it for the mistakes those signatures do not make
obvious.

## Task shape and process termination

If an exported function is missing from `zuru list`, compare it with the task
shape contract in the `task` package documentation before debugging zuru.
Remember that methods, generic functions, unsupported parameter types, and
non-`error` result values are not tasks.

Do not use `os.Exit` in composable tasks. zuru preserves interpreter-process
termination semantics (defers can be skipped and sibling script goroutines can
end), but classifies every requested code, including zero, as `kind:"exit"`
failure and keeps the zuru process exit status normalized to 1. Return `nil` or
an error instead.

The declarations in `github.com/podhmo/zuru/task` are compile-time stubs for
editors and Go tooling. zuru replaces them with host intrinsics at runtime;
compiled Taskfiles must not execute them directly.

## Composition boundaries

Use `task.Deps`, `task.SerialDeps`, and `task.F` for work the scheduler should
know about. Do not call task functions directly when you want deduplication,
graph events, or parallel execution. Direct calls are still appropriate for
small helper functions that are not tasks.

When a cycle diagnostic is verbose, read the innermost `dependency cycle at
<name>` first.

## Arguments

Declare typed parameters rather than parsing strings inside the task when the
value is part of the task interface. Machine-generated invocations should use
`--task-json`; named `params` keys are Go parameter names as written in the
Taskfile. Use JSON when values contain commas, whitespace, empty strings, or
when type fidelity matters. `[]string` parameters require JSON invocation;
variadic `...string` accepts trailing positional values.

## Imports, helpers, and tests

Taskfiles are ordinary Go source interpreted by minigo. Helper functions,
package-level state, and normal Go imports are subject to minigo's host/source
support boundaries. When helper declarations are split into another file, pass
every file explicitly with repeated `-f`; files in one invocation must be in
the same directory and package.

Use tagged Go tests only for pure helper logic, and zuru record/replay for
task execution or output-dependent branches. Compiled unit tests must not
invoke zuru intrinsics. The concrete filenames and commands are in the `task`
package documentation.

## Output and logging

Use `task.Log` for semantic progress/facts that an agent should consume as a
structured message. Use `fmt.Println` only for incidental human-ish output; it
becomes `script.output`. Writes from the script execution surface carry
task/span attribution, including parallel dependencies, but attribution is not
a reason to prefer unstructured output for semantic facts.
