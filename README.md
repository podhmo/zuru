# zuru

> **Note:** zuru は開発中です。CLI、event schema、Taskfile API はまだ変更される可能性があります。

zuru は minigo を使い、本物の Go コードを Taskfile として直接実行する JSONL-first の task runner です。agent が stdout の JSON Lines をそのまま解釈できることを重視しています。

## Install

```sh
go install github.com/podhmo/zuru/cmd/zuru@main
```

## Quick start

空の directory で次を実行します。

```sh
zuru init
zuru list
zuru run
zuru doctor
```

`zuru init` は最小の `Taskfile.go` を作ります。task を追加したら、exported top-level function と doc comment を書きます。

```go
//go:build task

package main

import "github.com/podhmo/zuru/task"

// Build builds the project.
func Build() error {
	return task.Run("go", "build", "./...")
}
```

実行時の working directory は Taskfile がある directory です。

## Help and version

```sh
zuru --help
zuru --version
```

`zuru help` / `zuru version` も使えます。出力は JSONL なので、人間が help 本文だけを読みたい場合は次のように抽出できます。

```sh
zuru --help | jq -r 'select(.type == "help") | .data.text'
```

## Taskfile API

Taskfile では `github.com/podhmo/zuru/task` を import します。API の正確な signature は次で確認します。

```sh
go doc github.com/podhmo/zuru/task
```

editor や `go doc` で型解決するには、Taskfile 側の Go module が `github.com/podhmo/zuru` を require している必要があります。`zuru doctor` が module、build tag、dependency の状態を診断します。

## Documents

- [design.md](docs/ja/design.md) — 現在の要求仕様
- [decisions.md](docs/ja/decisions.md) — 永続的な設計判断
- [open-questions.md](docs/ja/open-questions.md) — 未解決の論点
- [TODO.md](TODO.md) — 現在の作業 ledger
