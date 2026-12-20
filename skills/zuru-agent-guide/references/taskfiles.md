# Writing Taskfiles

Operational writer-side notes. API signatures, valid task shape, dependency
semantics, process termination, and the test-layout contract live in
`go doc github.com/podhmo/zuru/task` / pkg.go.dev. Do not treat this file as a
second API reference; use it for the mistakes those signatures do not make
obvious.

## Composition boundaries

Use `task.Deps`, `task.SerialDeps`, and `task.F` for work the scheduler should
know about. Do not call task functions directly when you want deduplication,
graph events, or parallel execution. Direct calls are still appropriate for
small helper functions that are not tasks.

When a cycle diagnostic is verbose, read the innermost `dependency cycle at
<name>` first.

## Arguments

Declare typed parameters rather than parsing strings inside the task when the
value is part of the task interface. Invocation spelling is a CLI concern;
check `zuru --help` rather than memorizing positional and JSON forms here.

## Imports, helpers, and tests

Taskfiles are ordinary Go source interpreted by minigo. Helper functions,
package-level state, and normal Go imports are subject to minigo's host/source
support boundaries. When helper declarations are split into another file, pass
every file explicitly with repeated `-f`.

Use tagged Go tests only for pure helper logic, and zuru record/replay for
task execution or output-dependent branches. Compiled unit tests must not
invoke zuru intrinsics. The concrete filenames and commands are in the `task`
package documentation.

## Output and logging

Use `task.Log` for semantic progress/facts that an agent should consume as a
structured message. Use `fmt.Println` only for incidental human-ish output.
Attribution is not a reason to prefer unstructured output for semantic facts.
