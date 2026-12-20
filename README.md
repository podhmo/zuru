# zuru

> **Note:** zuru is under active development. The CLI, event schema, and Taskfile API may still change.

zuru is a JSONL-first task runner that uses minigo to execute real Go code directly as a Taskfile. It is designed so agents can interpret the JSON Lines written to stdout as-is.

## Install

```sh
go install github.com/podhmo/zuru/cmd/zuru@main
```

## Runtime and Go toolchain

ビルド済みの zuru binary は Taskfile を内部で interpret するため、`zuru list` / `zuru run` 自体に Go compiler や Go module は不要です。zuru の `task` API と host-bound な標準ライブラリ package は `go` command がない環境でも使えます。一方、source interpretation が必要な標準ライブラリ package は readable な GOROOT、外部 module source は local source または既存の module cache を必要とします。editor、gopls、`go doc`、`go test` などの開発時 tooling には引き続き Go toolchain が必要です。

## Quick start

Run the following in an empty directory:

```sh
zuru init
zuru list
zuru run
zuru doctor
```

`zuru init` creates a minimal `Taskfile.go`. To add a task, write an exported top-level function with a doc comment.

```go
//go:build task

package main

import "github.com/podhmo/zuru/task"

// Build builds the project.
func Build() error {
	return task.Run("go", "build", "./...")
}
```

The working directory at runtime is the directory containing the Taskfile.

## Help and version

```sh
zuru --help
zuru --version
```

`zuru help` and `zuru version` are also available. Because the output is JSONL, humans who want to read only the help text can extract it as follows:

```sh
zuru --help | jq -r 'select(.type == "help") | .data.text'
```

## Taskfile API

Taskfiles import `github.com/podhmo/zuru/task`. Check the exact API signatures with:

```sh
go doc github.com/podhmo/zuru/task
```

For editors and `go doc` to resolve types, the Go module containing the Taskfile must require `github.com/podhmo/zuru`. `zuru doctor` diagnoses the module, build tag, and dependency state.

## Documents

- [examples](examples/) — executable demos for core Taskfile and JSONL event features
- [design.md](docs/ja/design.md) — current requirements and specification
- [decisions.md](docs/ja/decisions.md) — durable design decisions
- [open-questions.md](docs/ja/open-questions.md) — unresolved questions
- [TODO.md](TODO.md) — current work ledger
