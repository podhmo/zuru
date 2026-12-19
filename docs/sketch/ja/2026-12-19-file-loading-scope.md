# file loading scope の比較

created: 2026-12-19

## 目的

`docs/ja/design.md` §6.1 の file loading scope について、example 相当の sibling 自動取り込みと、zuru の explicit file set を実際に動かして比較する。

確認したいことは次の2つである。

- sibling 自動取り込みにはどのような弊害があるか
- explicit file set にすると何が防げ、何が失われるか

非目標:

- zuru 本体の runner implementation
- task discovery の静的解析精度全体
- multi-file task module / namespace の最終設計
- 実行性能の測定

## 結論

explicit file set を採用する方向は妥当そうである。sibling 自動取り込みは、root に置いた `Taskfile.go` が unrelated な application source を巻き込み、次の問題を起こし得る。

- task file 側と application source 側で symbol が衝突する
- build tag 付き sibling の `init` まで実行される
- unrelated な exported function が task list に混入する

一方で explicit file set には tradeoff がある。helper を sibling file に置いた場合、`-f` で明示しない限り解決されない。つまり implicit な convenience を捨てる代わりに、loading scope を予測可能にする方式である。

minigo v0.1.0 の `RunFiles` は `//go:build task` 付きの明示 file も実行できた。少なくとも今回の fixture では、zuru 側に複雑な upstream workaround は不要だった。

## 方法

実験コード: `experiments/file-loading-scope/`

再現条件:

- zuru branch: `devin/1797677990-initial-design`
- minigo: `v0.1.0`
- Go: `go1.27.1 linux/amd64`
- 実行日: 2026-12-19

実行:

```sh
cd experiments/file-loading-scope
go run .
```

実験は JSONL を出力する assertion 付き harness である。各 scenario で temporary directory に fixture を作り、次の2系統を比較した。

- `dirscope-auto-sibling`: `Engine.LoadDirScope` で `Taskfile.go` を load する。example と同じく sibling も読む
- `explicit-*`: `Engine.RunFiles` または `go/parser` で、明示した file set だけを扱う

## 観測

| scenario | dirscope-auto-sibling | explicit file set | 意味 |
| --- | --- | --- | --- |
| duplicate-symbol | `Duplicate redeclared in this block` で失敗 | 成功 | task-only file と application source の同名 symbol が衝突する |
| tagged-init-effect | `//go:build windows` sibling の `init` が走り、file を生成 | `init` は走らず file なし | build constraint を無視した副作用が出る |
| task-list-pollution | tasks が `Serve, Task` | tasks が `Task` のみ | unrelated な exported function が task 候補に混入する |
| helper-resolution / auto sibling | helper を解決して成功 | — | 自動取り込みは便利ではある |
| helper-resolution / explicit single file | — | `undefined: helper` で失敗 | explicit では未指定 helper が解決されない |
| helper-resolution / explicit file set | — | 成功 | `-f` で helper file を明示すれば解決できる |

代表的な error は次の通り。

```text
app.go:3:6: Duplicate redeclared in this block
    Taskfile.go:5:6: other declaration of Duplicate
```

```text
runtime trap: undefined: helper
at ./Taskfile.go:5:15 in main.Task()
```

harness は全 assertion を満たし exit code 0 だった。

## 解釈

### sibling 自動取り込みの弊害

最大の問題は correctness と安全性の境界が曖昧になることである。`Taskfile.go` だけを実行しているつもりでも、directory 内の unrelated な same-package file が index、task discovery、package initialization に参加する。

特に `init` の実行は output や filesystem に対する実効果を持つ。task runner が build script だけを実行するつもりでも、application package 側の初期化が走ると、意図しない file write や network access の原因になる。今回は file write のみで確認した。

build constraint を無視する点も弊害を強める。`//go:build task` のような通常 build から外すための tag は、task runner にとっては必要な一方、他の tag 付き file まで無条件に入ると platform-specific な file や experiment-only の file も実行対象になる。

task list pollution は致命的ではないが UX と automation を悪化させる。agent が task discovery 結果を使う場合、application の exported function が task に見えると誤実行につながる。

### explicit file set で変わること

explicit file set では、読み込む file が invocation input として明示される。これにより次が防げる。

- unrelated application source の parse / index / init
- task list への混入
- build tag 付き sibling の暗黙実行

失われるものは sibling helper の暗黙解決である。ただし `-f task_helpers.go` を追加すれば解決できるため、機能が失われるのではなく、暗黙から明示へ移る。agent から task runner を使う前提では、暗黙の directory scan より explicit な input のほうが再現性が高い。

### rejected alternatives

- **example と同じ `LoadDirScope` を使う**: root に置いた Taskfile が application source を巻き込むため採用しない。
- **task 専用 directory を要求する**: 巻き込みは減るが、Taskfile の置き場所を強制し、project root 基準の path も分かりにくくする。初期導入を重くする。
- **build tag 付き sibling だけ自動で読む**: 実装が magical で、`task` tag の解釈や platform tag の扱いを独自化する。explicit file set のほうが説明しやすい。

## 残っていること

- zuru 本体で repeated `-f` の parsing、静的 list、`RunFiles` による実行を実装する。これは `TODO.md` の foundation task に含める。
- file set をまたぐ import / namespace / task module が必要かは未解決だが、初期実装をブロックしない。必要になった時点で別途検証する。
- このレポートは command fake/spy/trace の実験とは独立している。command execution の観測・再現性は別レポートで扱う。
