# minigo observability issue triage の再確認

## 目的

minigo PR [#1571](https://github.com/podhmo/minigo/pull/1571) と issue [#1566](https://github.com/podhmo/minigo/issues/1566)–[#1570](https://github.com/podhmo/minigo/issues/1570) の triage 返答を zuru 側の行動に分類する。不安定な前提は実験または regression test で再確認する。

minigo 本体の実装や upstream API design をここでは行わない。ただし、zuru の agent-first observability / dry-run を成立させるために upstream 必要なものは「スコープ外」として捨てず、zuru の use case として minigo issue に説明する。

## 結論

| issue | zuru 側の分類 | 行動 |
| --- | --- | --- |
| [#1566](https://github.com/podhmo/minigo/issues/1566) builtin `print`/`println` capture | zuru 側では不可能。現在の upstream blocker | upstream 判断を追い、implementation fix を求める |
| [#1567](https://github.com/podhmo/minigo/issues/1567) engine-controlled stderr | facade で初期 surface は動くが、zuru の stderr JSONL contract を robust にするには upstream API が必要 | facade は interim として維持し、use case を upstream に説明する |
| [#1568](https://github.com/podhmo/minigo/issues/1568) output attribution | parallel ordinary output の attribution は embedder-side では不可能。zuru の core observability 上は必要 | `task.Log` は interim の attribution 導線とし、use case を upstream に説明する |
| [#1569](https://github.com/podhmo/minigo/issues/1569) load/init tracing | 初期 load classification は対応可能。lazy trigger/init attribution は現行 API では不可能で、正確な observability には upstream hook が必要 | 初期 trace は維持し、use case を upstream に説明する |
| [#1570](https://github.com/podhmo/minigo/issues/1570) filesystem effect hook | selected package-level coverage は対応可能。trusted dry-run/effect observability に必要な complete coverage は embedder-side では不可能 | selected coverage は interim とし、use case を upstream に説明する |

したがって zuru の active TODO は #1566 だけでなく、#1567–#1570 の upstream 判断と採用時の zuru 側対応も追う。現行の facade/patch/heuristic は最終 scope ではなく interim implementation と位置づける。

## zuru のユースケース

- **stderr stream**: Taskfile は普通の Go source なので、`fmt.Fprint(os.Stderr, ...)`、direct write、`cmd.Stderr = os.Stderr` を自然に使う。zuru は stdout/stderr をすべて JSONL event として agent に渡したい。facade patch は basic write では動くが、`*os.File` 互換 object を embedder ごとが再実装する形は脆い。
- **output attribution**: zuru は dependency を並列実行し、task/span 相関付きの JSONL event を agent が consume する前提である。`Lint` と `Build` が並列に `fmt.Println` や direct stdio write をしたとき、run-level の byte だけではどの task の進捗・警告か分からず、failure analysis や UI grouping ができない。`task.Log` への全面書き換えは「普通の Go source を書ける」という zuru の前提を弱める。
- **load/init tracing**: build script では helper package や codegen package の lazy load、package init の cost/side effect/failure が実行結果を左右する。agent が「なぜこの package を読んだか」「どの task が load cost を起こしたか」「init のどこで失敗したか」を説明するには、raw resolver event ではなく trigger 付き logical lifecycle event が必要である。
- **filesystem effects**: dry-run は agent が実行計画を検査するための機能である。`os.Create` / `os.OpenFile` で返った file handle への `WriteString` は普通の Go code としてよく現れるが、package-level symbol patch だけでは追えない。selected coverage だけでは、helper package や returned handle 経由の mutation を見落とした dry-run plan を agent が信用してしまう。

## 方法

確認対象:

- zuru base commit: `4451c88` (`main`)
- zuru が依存する minigo: `v0.1.0`
- minigo issue triage が確認した main: `97375a96`
- API inventory: `go doc github.com/podhmo/minigo.Option`, `go doc github.com/podhmo/minigo.Engine`, `go doc github.com/podhmo/minigo/runtime.VMCaller`

実行した確認:

```sh
go test ./...
(cd experiments/output-interception-surface && go run .)
(cd experiments/file-effect-coverage && go run .)
(cd experiments/load-classification && go run .)
(cd experiments/init-mode && go run .)
go test ./cmd/zuru -run TestDependencyScriptOutputHasNoTaskAttribution -count=1 -v
```

## 観測

- `output-interception-surface`: baseline では builtin `print`/`println` が process stderr に出て `WithOutput` に入らない。stderr facade patch では direct `os.Stderr` write、`fmt.Fprint(os.Stderr, ...)`、child process の stderr wiring を capture できるが、builtin print だけは capture できない。
- `file-effect-coverage`: `BoundSymbols("os")` は 92 symbols を返し、filesystem mutator 14 個と environment/process-state mutator 4 個を確認できた。patched `os.WriteFile` は source-interpreted helper package 経由でも event と実 mutation を両立した。`OpenFile` と returned handle method は coverage 外である。
- `load-classification`: user source、host-bound、host-internal、cached/ambiguous classification の prototype は pass した。ただし lazy load context marker は `false` で、resolver wrapper から trigger task は復元できない。
- `init-mode`: `GoCompatibleInit` では package init が期待通り実行される。`LazyInit` では uninitialized state による実行結果の崩れを再確認した。
- zuru regression test `TestDependencyScriptOutputHasNoTaskAttribution`: dependency 内の `fmt.Println` による `script.output` event は `task`/`span_id` を持たず、`task.Log` event は `Default` task と span を持つことを確認した。
- `go test ./...` は pass した。

## 解釈

stderr facade、selected filesystem coverage、初期 load classification は、minigo public API と zuru 側の patch/heuristic で prototype としては成立する。ただし、これらは zuru の最終的な observability/dry-run contract を満たす十分条件ではない。upstream API がない間の interim implementation とみなし、limitation を product scope として確定しない。

builtin `print`/`println` は script-visible `os.Stderr` binding を通らないため、zuru がどの facade を差し替えても capture できない。process-wide stderr capture は process global で、host output と混ざり、parallel attribution とも両立しないので zuru の通常実装には使わない。#1566 は upstream で implementation か contract を修正する必要がある。

ordinary output attribution も embedder-side の sound な workaround がない。`runtime.VMCaller.Task()` は host intrinsic の中では使えるが、`WithOutput` に渡るのは byte stream だけであり、writer は caller task を知らない。direct `os.Stdout`/`os.Stderr` write も同じ問題である。zuru は interim として ordinary output を run-level event にし、`task.Log` を attribution 付き導線にするが、これは upstream output context API の必要性を消すものではない。

## 残っていること

- `TODO.md` には #1566–#1570 の upstream 判断と、採用時に zuru の facade/patch/heuristic を置き換える entry を残す。
- `parallel-output-attribution`、`lazy-load-init-attribution`、`file-handle-effect-coverage` は「必要かどうか」ではなく、upstream API shape と zuru 側移行方法の open question として残す。
- minigo issue には、以前の「現時点では upstream 不要」という triage を zuru の use case 起点で補足し直す feedback を書く。
