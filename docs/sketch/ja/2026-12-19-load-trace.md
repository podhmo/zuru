# load trace の検証

created: 2026-12-19

## 目的

file loading scope の問題を `init` の有無ではなく「実行時にどの file/package が load されたか把握できるか」として検証し直す。

確認したいことは次の3つである。

- explicit file set でも listed file の `init` が実行されるか
- minigo v0.1.0 で entry file set と source import の load trace を host 側で観測できるか
- raw resolver trace をそのまま zuru の JSONL event にするときの限界は何か

非目標:

- `init` 自体を禁止・回避する設計
- package initialization の開始/終了 event の実装
- zuru 本体の event schema 最終確定
- 並列実行時の trace 順序保証

## 結論

結論として、`init` 自体は問題ではない。explicit file set にしても、明示的に列挙した file の `init` は実行される。task code が package initialization を持つこと自体は Go と同じで、zuru が防ぐべきものではない。

問題は scope の把握可能性である。sibling 自動取り込みでは invocation には `Taskfile.go` しか書かれていないのに、directory の内容によって実際の entry scope が変わる。explicit file set の価値は `init` を防ぐことではなく、entry scope を invocation input として固定し、load trace に出せることである。

minigo v0.1.0 でも load trace はかなり実現できる。`Engine.WithResolver` に wrapper resolver を挟むと、`RunFiles` の entry file set は `LocateFiles` / `LocateDir` として、lazy に materialize された source import は `Locate` として観測できた。各 event は `PackageMeta.GoFiles` を持つので、package 単位の実 file set も取れる。

ただし raw resolver trace をそのまま user-facing trace にしてはいけない。次の乖離がある。

- host-bound import (`fmt`) は resolver に現れない
- host binding の内部都合で source interpretation される package (`io/fs`) は、script が直接 import していなくても resolver に現れる
- `LoadDirScope` は entry file selection で resolver を通らない
- import の materialization は lazy で、未実行 function の中だけで使われる import は resolver に現れない
- static import scan は未使用分岐の import も拾うが、実際に load されたかは分からない

したがって zuru に必要なのは resolver event の生転写ではなく、少なくとも次を分けた logical load trace である。

1. invocation から確定した entry file set と、その static import scan
2. 実際に materialize された source package と file set
3. host-bound import / host-internal source load / user source import の区別

minigo v0.1.0 には `WithInitMode` / `LazyInit` があるが、これは init tracing hook ではなく、通常実行に使うと uninitialized package state を観測し得る inspection/tool 向け mode だった。`init` 自体は trusted task code の通常動作なので、初期設計で必須なのは init suppression ではなく load scope の観測である。init の厳密な開始/終了 trace が必要になった場合は別途 upstream hook を検討する。`InitMode` の検証は [minigo InitMode の検証](2026-12-19-init-mode.md) に記録した。

## 方法

実験コード: `experiments/load-trace/`

再現条件:

- zuru branch: `devin/1797677990-initial-design`
- minigo: `v0.1.0`
- Go: `go1.27.1 linux/amd64`
- 実行日: 2026-12-19

実行:

```sh
cd experiments/load-trace
go run .
```

実験は JSONL を出力する assertion 付き harness である。temporary module に次を作る。

- `Taskfile.go`: `//go:build task` 付き。`fmt` と same-module `subpkg` を import する
- `task_helpers.go`: `init` で sentinel file を書く helper
- `unrelated.go`: task とは無関係だが `init` で sentinel file を書く sibling
- `subpkg/sub.go`: source interpretation される same-module package。さらに `transitive` package を import する

`tracingResolver` は `resolve.Resolver` と `resolve.FileListResolver` を wrap し、`Locate` / `LocateDir` / `LocateFiles` の入力、`PackageMeta.GoFiles`、error を記録する。あわせて entry file の static import scan を `go/parser` で行った。

## 観測

| scenario | entry trace | init | import/load の観測 | 意味 |
| --- | --- | --- | --- | --- |
| explicit 2 files (`Taskfile.go`, `task_helpers.go`) | `LocateFiles` が2 file を返す | listed helper init は実行、unlisted unrelated init は非実行 | `subpkg` は entry dir から、`transitive` は `subpkg` dir から `Locate` に出る。`fmt` は出ず、host-internal `io/fs` は出る | explicit でも listed init は走る。entry scope は trace できる |
| explicit 3 files (2 files + `unrelated.go`) | `LocateFiles` が3 file を返す | unrelated init も実行 | trace にも `unrelated.go` が出る | explicitness は init を防がない。scope を明示するだけ |
| explicit single file | `LocateFiles` ではなく `LocateDir` が1 file を返す | helper/unrelated は非実行 | source import は `Locate` に出る | zuru は single/multi の API 差を logical event に正規化する必要がある |
| `LoadDirScope` | entry file selection の resolver event は出ない | helper/unrelated init は両方実行 | 成功後の `pkg.GoFiles` には3 file 残る | automatic sibling selection は resolver trace から欠ける。成功後 metadata では説明が遅く、error 時には欠ける |
| unused function 内だけで source import を使用 | entry は `LocateDir` | なし | `subpkg` は `Locate` に出ないが static import scan には出る | materialization trace と static dependency scan は別情報 |
| direct `io/fs` import と `os` host binding を併用 | `LocateFiles` が2 file を返す | listed helper init は実行 | `io/fs` は `from_dir` なしの1回だけ。static import scan には direct import が残る | cache 済み package の later user use は resolver event に出ない。origin は trigger であって利用者の全体像ではない |

`fmt` は host-bound import で、source resolver には現れなかった。一方 `os` の host binding が必要とする `io/fs` は `from_dir` を持たない internal load として現れた。これは script author が書いた dependency ではないが、実際に source interpretation が走るため trace から隠すと嘘になる。少なくとも user import と host-internal load は区別して表示する必要がある。

minigo v0.1.0 の implementation を読むと、script file の `ImportRef.Load` は caller context を引き継がず `context.Background()` で loader を呼んでいた。このため lazy import の resolver hit から、どの task goroutine が trigger したかを context では復元できない。初期版の `load.package` は task attribution を保証しない run-level event にする必要がある。

harness は全 assertion を満たし exit code 0 だった。

## 解釈

### explicit file set の意味の修正

explicit file set は `init` を防ぐ mechanism ではない。実際、3 file 目に `unrelated.go` を明示するとその `init` は実行された。これは Go の package initialization として正しい。

explicit file set の意味は、entry scope を invocation から一意に説明できることにある。`zuru run -f Taskfile.go -f task_helpers.go Build` なら、少なくとも entry file set は directory の現在の内容ではなく argv から確定する。これは agent が実行結果を解釈するうえで重要である。

### automatic sibling の主問題は traceability

sibling 自動取り込みでも `init` が走ること自体は当然である。問題は invocation が `Taskfile.go` だけを指定しているのに、`unrelated.go` のような file が entry scope に入り、その `init` まで走ることを実行前に説明しにくいことである。

さらに `LoadDirScope` は resolver を通らず、entry selection を wrapper resolver で観測できなかった。成功時には returned package の `GoFiles` を事後的に読めるが、parse/index error では package が返らないため、失敗した load の scope 説明が欠ける。zuru が automatic sibling を採用しない理由は、「init が悪い」ではなく「scope を stable input として提示・記録できない」である。

### load trace は2系統必要

raw resolver trace は実際に materialize された source package を示す。一方、static import scan は source text に書かれた dependency を示す。両者は一致しない。

unused function の実験では、`subpkg` を import する function が実行されない限り resolver hit は出なかった。しかし Taskfile を読む agent から見れば、`subpkg` は potential dependency である。逆に host-internal `io/fs` は source text に書かれていないが、実際には load される。

したがって zuru は少なくとも次の情報を分けるべきである。

- entry file ごとの declared imports
- 実際に materialize された source package。`from_dir` によって entry import と transitive import の因果 chain を観測する
- host-bound import、user source import、host-internal source load の classification

さらに direct `io/fs` import の実験では、`os` host binding が先に内部利用した `io/fs` が cache され、user code 側の direct use では新しい resolver hit が出なかった。つまり `load.package` の origin は「最初に load を trigger したもの」であり、その package の全利用者を表さない。user import かどうかは static import scan 側と join して判断する必要がある。

### rejected alternatives

- **init を防ぐことを explicit file set の目的にする**: 実験で否定された。listed file の init は走るし、task code の init は Go と同じく必要な場合がある。
- **resolver event をそのまま JSONL に出す**: host-bound import が欠け、host-internal load が混ざり、lazy materialization と static dependency を混同する。
- **`pkg.GoFiles` の事後表示だけにする**: `RunFiles` は package object を返さず、`LoadDirScope` の error 時には file set が残らない。zuru は load 開始前/中に trace する必要がある。
- **host-internal load を隠す**: script author の dependency ではないが、実際に load される source なので隠すと trace が不完全になる。`origin` / `kind` を付けて区別する。
- **origin を package の唯一の利用者分類にする**: cache により user import と host-internal use が同一 package instance に集約される。origin は trigger の情報であって、usage classification は static scan と組み合わせる。

## 残っていること

- zuru 本体に logical load trace event を実装する。entry file set、declared imports、materialized source package、host/internal classification を JSONL に出す作業は `TODO.md` に追加する。
- host-bound import の materialization と host-internal source load を public API だけで完全に分類できるかは未確定である。`io/fs` のような internal load の扱い、必要なら minigo upstream hook の要否を open question に残す。
- `WithInitMode` は挙動調整 option であり、package initialization の開始/終了を観測する tracing hook ではない。init 自体は初期版では抑制しないが、debugging 用に init event が必要かは必要になった時点で別途判断する。
