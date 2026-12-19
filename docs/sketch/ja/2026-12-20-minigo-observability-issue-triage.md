# minigo observability issue triage の再確認

## 目的

minigo PR [#1571](https://github.com/podhmo/minigo/pull/1571) と issue [#1566](https://github.com/podhmo/minigo/issues/1566)–[#1570](https://github.com/podhmo/minigo/issues/1570) の triage 返答を zuru 側の行動に分類する。不安定な前提は実験または regression test で再確認する。

minigo 本体の実装や upstream API design をここでは行わない。また、parallel output attribution が zuru の product requirement に入るかどうかもここでは決めない。

## 結論

| issue | zuru 側の分類 | 行動 |
| --- | --- | --- |
| [#1566](https://github.com/podhmo/minigo/issues/1566) builtin `print`/`println` capture | zuru 側では不可能。現在の upstream blocker | upstream 判断を追う TODO を残し、issue に zuru 側の結論を feedback する |
| [#1567](https://github.com/podhmo/minigo/issues/1567) engine-controlled stderr | zuru 側では対応可能。facade は初期 surface で安定 | 実装済み。upstream API は不要なので active TODO から外す |
| [#1568](https://github.com/podhmo/minigo/issues/1568) output attribution | parallel ordinary output の attribution は embedder-side では不可能。requirement は未決定 | `task.Log` だけを attribution 付き導線とする現行 contract を regression test で固定し、issue に feedback する。product requirement は open question に残す |
| [#1569](https://github.com/podhmo/minigo/issues/1569) load/init tracing | 初期 load classification は対応可能。lazy trigger/init attribution は現行 API では不可能だが初期 scope 外 | 実装済み。conditional gap は既存 open question に残す |
| [#1570](https://github.com/podhmo/minigo/issues/1570) filesystem effect hook | selected package-level coverage は対応可能。complete coverage は不可能だが初期 scope 外 | 実装済み。conditional gap は既存 open question に残す |

したがって zuru の active TODO は #1566 の upstream 判断への追随だけに絞る。#1567–#1570 の upstream hook は minigo 側でも「今は追加しない」と判断されたため、方向が決まった時点で置き換えるという broad な TODO は残さない。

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

stderr facade、selected filesystem coverage、初期 load classification は、minigo public API と zuru 側の patch/heuristic で初期 scope に十分成立する。これらは upstream hook がなくても現在の zuru contract を実装できる。

一方、builtin `print`/`println` は script-visible `os.Stderr` binding を通らないため、zuru がどの facade を差し替えても capture できない。process-wide stderr capture は process global で、host output と混ざり、parallel attribution とも両立しないので zuru の通常実装には使わない。#1566 は upstream で implementation か contract を修正する必要がある。

ordinary output attribution も embedder-side の sound な workaround がない。`runtime.VMCaller.Task()` は host intrinsic の中では使えるが、`WithOutput` に渡るのは byte stream だけであり、writer は caller task を知らない。direct `os.Stdout`/`os.Stderr` write も同じ問題がある。したがって zuru の初期 contract は「structured attribution が必要なら `task.Log` を使い、ordinary `fmt.Print*` / direct stdio write は run-level output」とするので正しい。parallel ordinary output attribution が必須 requirement になった場合だけ upstream API design が必要になる。

## 残っていること

- `TODO.md` には #1566 の upstream 判断を追随する entry だけを残す。
- `parallel-output-attribution`、`lazy-load-init-attribution`、`file-handle-effect-coverage` は product requirement または complete coverage が必要になった時点で再検討する open question として残す。
- #1566、#1568、#1569、#1570 には zuru 側の conclusion を minigo issue に feedback する。#1569/#1570 は初期 scope では対応可能だが、exact attribution / complete coverage が不可能な部分を明示する。
