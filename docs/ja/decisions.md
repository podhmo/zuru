# Decisions

この文書は zuru の設計判断と、その判断に至った理由・検証結果を記録する。現在の要求仕様は [design.md](design.md) を読み、未解決の論点は [open-questions.md](open-questions.md) を読む。ここには実験や upstream triage の結果を残すが、新しい要件はここではなく design.md に反映する。

## 記録の粒度

- 1項目は「決定」「理由」「影響」「証拠」を持つ
- 判断が変わった場合は古い項目を消さず、新しい項目から supersede する
- 実験の詳細は `docs/sketch/ja/` に残し、ここには結論とリンクだけを書く

## 2026-12-20: design / decisions / open questions の分離

**決定:** `design.md` は現在の要求仕様だけを書く文書とし、設計判断の理由・検証結果・upstream triage の履歴は `decisions.md` に記録する。`open-questions.md` には未解決の論点だけを残し、解決済み entry は残さない。

**理由:** `design.md` に要求仕様と行ったことの記録が混在すると、現在の要求なのか過去の観測なのかが読み手から分かりにくい。

**影響:** 新しい設計判断をするときは、判断記録を `decisions.md` に追加し、必要なら要求本文を `design.md`、未解決事項を `open-questions.md` に分けて更新する。

## 2026-12-20: minigo observability upstream necessity の calibrated 分類

**決定:** minigo の observability gap を一律に upstream requirement とはみなさない。embedder-side の限界、zuru 側の重要度、minigo 側へ一般化できるメリットを分けて扱う。

- #1566 builtin `print`/`println`: `WithOutput` の documented contract と実装が衝突するので upstream blocker として追随する
- #1567 engine-controlled stderr: facade prototype が基本 surface で動き、実害は未確認なので現時点では blocker にしない。stdout/stderr の対称性は upstream メリットとして伝える
- #1568 output attribution: parallel ordinary output は embedder-side で sound に attribution できず、concurrent embedded execution の output correlation として upstream design question に値する
- #1569 load/init tracing: 現在の zuru contract は run-level load trace で足りるので defer を受け入れる。lazy trigger/init attribution は debugging 精度改善候補
- #1570 filesystem effects: trusted dry-run では returned handle coverage が重要だが、complete coverage は upstream scope が大きいので即時 blocker にせず design tradeoff として扱う

**理由:** zuru に便利なことと minigo upstream が持つべき requirement は同じではない。一方、zuru 側で workaround prototype が動くことと upstream API が不要なことも同じではない。

**影響:** active TODO は #1566、#1568、#1570 の upstream 判断追随に絞る。#1567/#1569 は実害が具体化した場合だけ再検討する。

**証拠:** [minigo observability issue triage の再確認](../sketch/ja/2026-12-20-minigo-observability-issue-triage.md)

## 2026-12-19: output attribution の interim contract

**決定:** ordinary `fmt.Println` / direct stdio write は run-level `script.output` とし、`task` / `span_id` を推測で付けない。attribution が必要な structured log は `task.Log` を使う。

**理由:** minigo v0.1.0 の output writer には caller task context がない。parallel execution では byte stream から emitting task を復元できず、single task でも推測による attribution は contract を曖昧にする。

**影響:** `task.Log` は task attribution を保証する。ordinary output attribution は upstream design question として残し、現行 schema の例外にはしない。

**証拠:** [output interception surface の検証](../sketch/ja/2026-12-19-output-interception-surface.md)、`TestDependencyScriptOutputHasNoTaskAttribution`

## 2026-12-19: stderr/output interception boundary

**決定:** stdout は `minigo.WithOutput` に渡す writer で capture する。stderr は zuru 側の facade で capture する interim implementation にする。builtin `print`/`println` は minigo v0.1.0 では capture できない例外として扱う。

**理由:** script-visible `os.Stdout` は engine configured output に向くが、`os.Stderr` には同等の abstraction がない。stderr facade は direct write、`fmt.Fprint(os.Stderr, ...)`、command wiring の基本 surface を cover できるが、builtin print は script-visible binding を通らない。

**影響:** process-wide stderr capture は通常実装にしない。facade の具体的な互換性破綻が見つかった場合は zuru 内に複雑な例外処理を増やさず、minigo#1567 に evidence を足す。

**証拠:** [output interception surface の検証](../sketch/ja/2026-12-19-output-interception-surface.md)

## 2026-12-19: file effect coverage policy

**決定:** 初期 zuru は high-value package-level filesystem/environment mutator の explicit coverage に限定する。coverage 外であることを event/data/docs に明示し、filesystem mutation の全量 capture を保証しない。

**理由:** central filesystem-effect hook は存在しない。selected package-level patch は source-interpreted helper package 経由でも観測できるが、returned file handle method、unpatched API、host-internal operation、subprocess 内部 mutation は coverage 外である。

**影響:** dry-run で `Create` / `OpenFile` / `CreateTemp` / `MkdirTemp` のように安全な fake handle や generated path を返せない API は strict unsupported error にし、成功したかのように見せない。

**証拠:** [file effect coverage policy の検証](../sketch/ja/2026-12-19-file-effect-coverage.md)、[output interception surface の検証](../sketch/ja/2026-12-19-output-interception-surface.md)

## 2026-12-19: load trace と init mode

**決定:** `run` は minigo `GoCompatibleInit` を使い、listed file の `init` を Go と同じく実行する。`LazyInit` は inspection/tool 向けであり、通常 run には使わない。初期 load trace は explicit file set、declared imports、actual materialization、host/user/internal/ambiguous classification を run-level event で出す。

**理由:** `LazyInit` は uninitialized package state を観測し得る。load trace では host-bound import が resolver event に現れず、host-internal source load が現れるため、raw resolver event の生転写では利用者が invocation scope を説明できない。

**影響:** lazy import の trigger task attribution、parallel load cost attribution、package init duration/failure event は初期 schema に入れない。これらは debugging 精度改善候補として open question に残る。

**証拠:** [load trace の検証](../sketch/ja/2026-12-19-load-trace.md)、[logical load trace の host/user/internal 分類の検証](../sketch/ja/2026-12-19-load-classification.md)、[minigo InitMode の検証](../sketch/ja/2026-12-19-init-mode.md)

## 2026-12-19: explicit file loading scope

**決定:** default は `./Taskfile.go` 1ファイルだけとし、helper は repeated `-f` で明示する。`LoadDirScope` ベースの sibling 自動取り込みは採用しない。

**理由:** project root の Taskfile で unrelated application source まで読み込み得ること、entry file selection が resolver を通らず load trace を説明できないこと、parse/index error 時に file set を失うことがあるため。

**影響:** `list` と `run` は同じ file set を使う。directory 全体や import graph の自動 discovery は初期 scope に入れない。

**証拠:** [file loading scope の比較](../sketch/ja/2026-12-19-file-loading-scope.md)

## 2026-12-19: Taskfile Go tooling layout

**決定:** `Taskfile.go` + `//go:build task` layout を維持する。通常の `go test` / `go build` / gopls diagnostics から外れるのは受け入れ、whole-package check には `-tags task` / `GOFLAGS=-tags=task` を使う。

**理由:** Taskfile を application build に混ぜず、Go source と editor support の利点は維持したい。module-less execution は runtime fallback として残すが、editor/type-check support は module + zuru dependency を前提にする。

**影響:** `zuru init` / `doctor` で導線を補う。single-file smoke check には named file mode を使う。

**証拠:** [Taskfile の Go tooling UX の検証](../sketch/ja/2026-12-19-taskfile-go-tooling.md)

## 2026-12-19: subdirectory composition model

**決定:** 初期の正式 composition model は same-module subpackage による code reuse、`zuru run -f subdir/Taskfile.go` による direct execution、recursive zuru subprocess による delegation に限定する。in-process namespace API と cross-directory file list は初期 scope に入れない。

**理由:** cross-directory file list は Go/minigo の file-list rule に反する。in-process namespace API は event span、cancellation、dedup、module boundary、engine lifecycle、task identity、run-scoped binding の設計を必要とする。

**影響:** recursive subprocess の child JSONL event forwarding は保証しない。不足が具体化した場合だけ engine-per-directory namespace を再検討する。

**証拠:** [subdirectory task の呼び方](../sketch/ja/2026-12-19-subdirectory-tasks.md)、[composition model と cache policy の整理](../sketch/ja/2026-12-19-composition-cache-policy.md)

## 2026-12-19: engine/session lifecycle

**決定:** 初期実装は per-run engine とし、1 invocation 内では唯一の session state を複数 top-level task と dependency graph で共有する。independent run 同士で engine/session を使い回さない。

**理由:** 同じ engine/session の再利用は package state、init 済み状態、cancelled run の partial mutation を次回 run に漏らし得る。parallel dependency は same script process の意味論を必要とする。

**影響:** 将来の `NewSession` reuse は run-scoped binding を fresh に再 bind できる場合だけ検討する。`AssetCache` は FileSet、parsed files、package indexes だけを共有し、execution state は共有しない。

**証拠:** [engine/session lifecycle の検証](../sketch/ja/2026-12-19-engine-session-lifecycle.md)

## 2026-12-19: task invocation と error taxonomy

**決定:** positional args は declaration order に対応し、string 以外の scalar param は static type に従って parse する。canonical structured invocation は repeated `--task-json` とし、ordered `args` array と parameter-name keyed `params` object を受理する。missing/unknown/duplicate/conversion failure は usage error にする。

**理由:** Go に default argument がなく、minigo は CLI string を scalar type に暗黙変換しない。人間向け省略形と agent 向け canonical form を分ける必要がある。

**影響:** error object kind は `usage` / `load` / `trap` / `panic` / `task` / `dependency` / `command` / `effect` / `replay` / `cancelled` / `internal` とし、exit status は成功 0、task/run 系失敗 1、usage error 2、zuru internal error 3、cancellation 130 にする。

**証拠:** [task args と error taxonomy の検証](../sketch/ja/2026-12-19-task-invocation-errors.md)

## 2026-12-19: command fake/replay key と secret policy

**決定:** command fake は外部 wrapper や PATH hack ではなく command execution layer に埋め込む。replay key は canonical argv、normalized dir、stdin digest、explicit env digest、per-key occurrence counter から作る。captured stdout/stderr/exit code は fixture に verbatim で保存し、fixture は sensitive artifact として扱う。

**理由:** 実コマンドなしで output-dependent branch を test するには stdout/stderr/exit code が必要である。argv+dir+occurrence だけでは same-argv parallel command の logical identity が入れ替わる。

**影響:** 自動 redaction は保証しない。stdin と explicit env は値ではなく canonical digest にし、inherited environment は全量保存しない。fixture を commit する場合は利用者が review/sanitize する。

**証拠:** [command fake/spy/trace の検証](../sketch/ja/2026-12-19-command-fake-trace.md)、[parallel command replay key と secret policy の検証](../sketch/ja/2026-12-19-parallel-command-replay-key.md)

## 2026-12-19: cache invalidation policy

**決定:** automatic output cache と content-hash based invalidation は zuru の core value に入れない。初期実装では explicit な mtime helper `task.Target` までに留める。

**理由:** correct cache には input declaration、env/cwd dependency、tool version、partial write、fake replay との整合が必要である。observability contract が安定する前に入れると「何が実行されなかったか」を説明しにくい。

**影響:** 将来必要になった場合は cache 専用 experiment と open question を新たに作る。

**証拠:** [composition model と cache policy の整理](../sketch/ja/2026-12-19-composition-cache-policy.md)

## 2026-12-19: core output/model decisions

**決定:** zuru process の stdout は machine-readable JSONL とし、zuru 自身は process stderr を通常使わない。human-readable rendering は主出力に混ぜない。task model は mage-like な Go function とし、YAML DSL にはしない。Taskfile は trusted code で、sandbox を目的にしない。public API は `task` package に限定する。

**理由:** agent は色付き文字列ログではなく型付き event stream を consume できる必要がある。Taskfile は普通の Go source として書けることが中心要件であり、runner internals の自由な変更を残すため public surface を小さくする。

**影響:** dry-run も文字列ではなく structured event を出す。command fake は zuru の command execution layer に埋め込む。
