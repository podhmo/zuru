# file loading scope の比較

created: 2026-12-19

## 目的

`docs/ja/design.md` §6.1 の file loading scope について、example 相当の sibling 自動取り込みと、zuru の explicit file set を実際に動かして比較する。

確認したいことは次の3つである。

- sibling 自動取り込みにはどのような弊害があるか
- explicit file set にすると何が防げ、何が失われるか
- 弊害は `init` 実行そのものなのか、loading scope の把握不可能性なのか

非目標:

- zuru 本体の runner implementation
- task discovery の静的解析精度全体
- multi-file task module / namespace の最終設計
- 実行性能の測定

## 結論

explicit file set を採用する方向は妥当そうである。ただし初期の解釈を修正する。主問題は `init` が実行されること自体ではない。explicit file set でも、明示的に列挙した file の `init` は実行されるし、task code の package initialization は Go と同じく必要な場合がある。

主問題は loading scope の把握不可能性である。sibling 自動取り込みは、root に置いた `Taskfile.go` が unrelated な application source を巻き込み、invocation だけからは実際の entry scope を説明しにくい。結果として次が起こり得る。

- task file 側と application source 側で symbol が衝突する
- build tag 付き sibling まで entry scope に入り、その `init` が実行される
- unrelated な exported function が task list に混入する

一方で explicit file set には tradeoff がある。helper を sibling file に置いた場合、`-f` で明示しない限り解決されない。つまり implicit な convenience を捨てる代わりに、loading scope を invocation input として固定し、load trace に出せるようにする方式である。

minigo v0.1.0 の `RunFiles` は `//go:build task` 付きの明示 file も実行できた。少なくとも今回の fixture では、zuru 側に複雑な upstream workaround は不要だった。load trace 自体の追加検証は [load trace の検証](2026-12-19-load-trace.md) に分けた。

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

最大の問題は scope の把握不可能性である。`Taskfile.go` だけを実行しているつもりでも、directory 内の unrelated な same-package file が index、task discovery、package initialization に参加する。invocation を見ても実際にどの file が entry scope に入ったか分からず、agent が結果や副作用を解釈しにくい。

`init` の実行は output や filesystem に対する実効果を持つが、これは explicit file set でも listed file については同じである。したがって `init` 自体を弊害とみなすのは不正確である。問題は、利用者が指定していない unrelated file の `init` が暗黙の scope 拡大によって走ることである。今回は file write のみで確認した。

build constraint を無視する点も弊害を強める。`//go:build task` のような通常 build から外すための tag は、task runner にとっては必要な一方、他の tag 付き file まで無条件に入ると platform-specific な file や experiment-only の file も実行対象になる。

task list pollution は致命的ではないが UX と automation を悪化させる。agent が task discovery 結果を使う場合、application の exported function が task に見えると誤実行につながる。

### explicit file set で変わること

explicit file set では、読み込む entry file が invocation input として明示される。これにより次が防げる。

- unrelated application source の暗黙の parse / index / init
- task list への暗黙の混入
- build tag 付き sibling の暗黙実行

ただし listed file の init は防げないし、防ぐべきでもない。explicitness は副作用を止める机制ではなく、scope を説明・記録できるようにする机制である。

失われるものは sibling helper の暗黙解決である。ただし `-f task_helpers.go` を追加すれば解決できるため、機能が失われるのではなく、暗黙から明示へ移る。agent から task runner を使う前提では、暗黙の directory scan より explicit な input のほうが再現性が高い。さらに `RunFiles` は resolver wrapper 経由で entry file set を観測できるため、load trace とも相性がよい。

### rejected alternatives

- **example と同じ `LoadDirScope` を使う**: root に置いた Taskfile が application source を巻き込むため採用しない。
- **task 専用 directory を要求する**: 巻き込みは減るが、Taskfile の置き場所を強制し、project root 基準の path も分かりにくくする。初期導入を重くする。
- **build tag 付き sibling だけ自動で読む**: 実装が magical で、`task` tag の解釈や platform tag の扱いを独自化する。explicit file set のほうが説明しやすい。

## 残っていること

- zuru 本体で repeated `-f` の parsing、静的 list、`RunFiles` による実行を実装する。これは `TODO.md` の foundation task に含める。
- entry file set、declared imports、materialized source package の logical load trace を実装する。追加検証は [load trace の検証](2026-12-19-load-trace.md) を参照。
- file set をまたぐ import / namespace / task module が必要かは未解決だが、初期実装をブロックしない。必要になった時点で別途検証する。
- このレポートは command fake/spy/trace の実験とは独立している。command execution の観測・再現性は別レポートで扱う。
