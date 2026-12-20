# minigo observability issue triage の再確認

## 目的

minigo PR [#1571](https://github.com/podhmo/minigo/pull/1571) と issue [#1566](https://github.com/podhmo/minigo/issues/1566)–[#1570](https://github.com/podhmo/minigo/issues/1570) の triage 返答を zuru 側の行動に分類する。不安定な前提は実験または regression test で再確認する。

minigo 本体の実装や upstream API design をここでは行わない。また、zuru に便利というだけで upstream requirement とみなさない。zuru 側の必要性を吟味したうえで、minigo に一般化できるメリットがあるもの、または minigo 側が見落としている可能性のある観点だけを use case として伝える。

## 結論

| issue | zuru 側の分類 | 行動 |
| --- | --- | --- |
| [#1566](https://github.com/podhmo/minigo/issues/1566) builtin `print`/`println` capture | zuru 側では不可能。`WithOutput` の documented contract と実装が衝突する upstream bug/contract mismatch | implementation fix を第一候補として upstream 判断を追う |
| [#1567](https://github.com/podhmo/minigo/issues/1567) engine-controlled stderr | facade prototype は基本 surface で動く。engine-controlled stderr は stdout/stderr の対称性という minigo 側メリットがあるが、facade による具体的な破綻は未確認 | facade は interim として維持し、blocker とまでは主張しない。限界が具体化したら upstream に evidence を足す |
| [#1568](https://github.com/podhmo/minigo/issues/1568) output attribution | parallel ordinary output の attribution は embedder-side では不可能。zuru では重要度が高く、minigo の concurrent embedding でも一般化し得る観点 | `task.Log` は interim の attribution 導線とし、upstream API shape を押し付けず correlation の use case を説明する |
| [#1569](https://github.com/podhmo/minigo/issues/1569) load/init tracing | 初期 load classification は対応可能。lazy trigger/init attribution は診断価値があるが、現在の zuru contract では run-level trace で足りており foundation blocker ではない | defer 判断を受け入れる。load cost や init failure の説明不足が実害として具体化したら再検討する |
| [#1570](https://github.com/podhmo/minigo/issues/1570) filesystem effect hook | selected package-level coverage は対応可能。trusted dry-run の精度を上げるには returned handle coverage が重要で、host filesystem boundary は minigo 側にも一般メリットがある。ただし complete coverage は大きい設計 scope | selected coverage は interim とし、trusted dry-run use case を伝える。complete coverage を即時要求はしない |

したがって zuru の active TODO は #1566 を中心にしつつ、#1568/#1570 は upstream design の結論が出たときの zuru 側移行を追う。#1567/#1569 は現時点では blocker として扱わず、interim workaround または run-level observability で進める。

## zuru のユースケースと吟味

- **stderr stream**: Taskfile は普通の Go source なので、`fmt.Fprint(os.Stderr, ...)`、direct write、`cmd.Stderr = os.Stderr` を自然に使う。zuru は stdout/stderr を JSONL event として agent に渡したい。facade patch は basic write では動くため、現時点で zuru が詰まっているわけではない。一方、script-visible stdout が engine-controlled で stderr だけ real process file なのは minigo embedding API として非対称であり、embedder ごとの `*os.File` 互換 object 再実装は保守負担になる。これは upstream に伝える価値があるが、強い blocker とまでは言えない。
- **output attribution**: zuru は dependency を並列実行し、task/span 相関付きの JSONL event を agent が consume する前提である。`Lint` と `Build` が並列に `fmt.Println` や direct stdio write をしたとき、run-level の byte だけではどの task の進捗・警告か分からず、failure analysis や UI grouping が弱くなる。`task.Log` への全面書き換えは「普通の Go source を書ける」という zuru の前提を弱める。minigo 側にも、script goroutine/task が並列に動く embedding で output correlation が必要になる一般観点がある。
- **load/init tracing**: helper package や codegen package の lazy load、package init の cost/side effect/failure を説明できると debugging には有用である。ただし zuru の現行 contract は load scope の透明性を run-level event で示すところまでで、trigger task 単位の正確な cost attribution までは要求していない。現時点では upstream defer が妥当で、実害が具体化してから再検討すべきである。
- **filesystem effects**: dry-run は agent が実行計画を検査するための機能である。`os.Create` / `os.OpenFile` で返った file handle への `WriteString` は普通の Go code としてよく現れ、package-level symbol patch だけでは追えない。selected coverage だけでは helper package や returned handle 経由の mutation を見落とした dry-run plan を agent が信用してしまう。minigo 側にも host filesystem boundary の observability/interception を一箇所に持つメリットがあるが、complete coverage は upstream の責務範囲を大きく広げるため、即時実装要求ではなく design tradeoff として伝えるべきである。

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

stderr facade、selected filesystem coverage、初期 load classification は、minigo public API と zuru 側の patch/heuristic で prototype としては成立する。ただし、成立することと upstream API が不要であることは同じではない。逆に、zuru に便利であることと upstream requirement であることも同じではない。issue ごとに、embedder-side の限界、zuru の product 上の重要度、minigo 側へ一般化できるメリットを分けて判断する。

builtin `print`/`println` は script-visible `os.Stderr` binding を通らないため、zuru がどの facade を差し替えても capture できない。process-wide stderr capture は process global で、host output と混ざり、parallel attribution とも両立しないので zuru の通常実装には使わない。#1566 は documented contract と実装の不一致なので upstream で implementation か contract を修正する必要がある。

ordinary output attribution も embedder-side の sound な workaround がない。`runtime.VMCaller.Task()` は host intrinsic の中では使えるが、`WithOutput` に渡るのは byte stream だけであり、writer は caller task を知らない。direct `os.Stdout`/`os.Stderr` write も同じ問題である。zuru は interim として ordinary output を run-level event にし、`task.Log` を attribution 付き導線にする。upstream では zuru の task 概念ではなく、concurrent script execution の output correlation として説明するのが適切である。

## 残っていること

- `TODO.md` には #1566、#1568、#1570 の upstream 判断と、採用時に zuru の facade/patch/heuristic を置き換える entry を残す。#1567/#1569 は blocker として追わない。
- `parallel-output-attribution` と `file-handle-effect-coverage` は upstream API shape と zuru 側移行方法の open question として残す。`lazy-load-init-attribution` は診断精度の改善候補として残すが、現行 foundation の blocker にはしない。
- minigo issue には、以前の「すべて upstream requirement」という強い framing を補正し、zuru 側の重要度と minigo 側メリットを分けた feedback を書く。
