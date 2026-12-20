# examples デモ群の設計メモ

created: 2026-12-20

## 目的

`examples/` に、zuru の主要機能を実際に動かしながら学べる小さなデモ群を作る。単なる API 一覧ではなく、利用者が次の3つの立場で必要な情報へ到達できるようにする。

1. **はじめて Taskfile を書く人**: task の置き方、引数、依存関係、日常的なコマンド実行を真似できる
2. **実用 repository へ導入する人**: ファイル分割、subdirectory、生成物、dry-run、test 戦略を判断できる
3. **agent / machine consumer を書く人**: JSONL event の読みどころ、エラー分類、record/replay の扱いを観測できる

非目標:

- zuru の全機能を網羅するリファレンスを作ること。canonical な API reference は `go doc github.com/podhmo/zuru/task` と `zuru help` に残す
- 壊れた Taskfile の自動修復機能を作ること
- examples を CI の厳密な golden test 化すること。ただし手動で全例を実行できる状態にはする
- untrusted code の sandbox としての使い方を示すこと。Taskfile は trusted code である

## examples 全体に載せる情報

各 example は、長いチュートリアルではなく「何を観測するデモか」がすぐ分かる形にする。共通して載せる情報は次の通り。

| 情報 | 理由 |
| --- | --- |
| デモの目的と学べる機能 | 利用者が自分の目的に合う example を選べるようにする |
| 実行コマンド | コピーしてそのまま試せるようにする |
| 注目する event type | zuru の価値が人間向けログではなく JSONL observability にあるため |
| ファイル・プロセス・環境への副作用 | 実行前に何が作られるかを判断できるようにする |
| 非目標・対応する落とし穴 | API reference に書けない運用境界を示す |
| 関連する次の example / reference | 機能の組み合わせ方へ進めるようにする |

`examples/README.md` には matrix 形式で対象機能を置き、個別 README には再現手順と観測ポイントを置く。README だけを読んで満足するのではなく、実際に `zuru run` して JSONL を見る構成にする。

## 用意するテーマ

番号付き directory にし、読む順序を安定させる。各 directory は independent な Taskfile set とし、root module 内で `-tags task` の type-check 対象にできるようにする。

| directory | テーマ | 主な機能 | 観測ポイント |
| --- | --- | --- | --- |
| `01-taskfile-basics` | task discovery と typed arguments | `Default`、doc comment、`task.Log`、positional / `--task-json`、環境変数 | `task.info`、`task.start`、`log`、`run.end` |
| `02-dependencies` | dependency composition | `Deps`、`SerialDeps`、`F`、dedup、parallel lifecycle | `dep.edge`、`task.skip`、interleave する `task.start/end` |
| `03-commands-events` | subprocess と event 消費 | `Run`、`Sh`、`Output`、stdout capture の違い、失敗コマンド | `cmd.start`、`cmd.stdout`、`cmd.stderr`、`cmd.end`、`script.output` |
| `04-files-dry-run` | filesystem effect と up-to-date 判定 | `os.MkdirAll`、`os.WriteFile`、`task.Target`、`--dry-run`、`--trace-effects` | `effect.start/end`、dry-run skip、Target による分岐 |
| `05-record-replay-testing` | Taskfile の test 戦略 | pure helper の tagged Go test、command record/replay、output-dependent control flow | replay fixture、`task.Output` の deterministic な再現 |
| `06-project-layout` | 複数 file と subdirectory | repeated `-f`、helper 分割、subdirectory Taskfile、recursive zuru subprocess | sibling file load、cwd anchor、child JSONL |
| `07-error-taxonomy` | 失敗の分類と診断 | task error、command error、dependency error、cycle、usage error | `error.kind`、exit status、依存失敗時の lifecycle |

## テーマごとの内容方針

### 01-taskfile-basics

最初の入口だが、`zuru init` の写しにはしない。init が「生成される最小の representative Taskfile」であるのに対し、example は「なぜその形を書くのか」をREADMEで説明する。typed arguments は positional と canonical JSON invocation の両方を示し、comma や空白を含む値は `--task-json` を使う理由を書く。

### 02-dependencies

`Deps` と `SerialDeps` を比較し、parallel だからこそ event ordering ではなく span / task attribution を見る必要があることを示す。同一 dependency を複数回指定したときの dedup と `task.skip` も入れる。失敗系は詳細な taxonomy に分け、ここでは happy path に留める。

### 03-commands-events

`task.Run` / `task.Sh` / `task.Output` の選択基準を実演する。`Output` の stdout が event stream に出ず返り値になること、`stderr` は stream されることを確認できるようにする。README では `jq` による JSONL の読み方を示し、人間向け renderer を zuru本体に持たない方針と揃える。

### 04-files-dry-run

実際に `out/` へ書き込む task を用意し、real run と dry-run の違いを観測する。`--trace-effects` を付けた real run、`--dry-run`、up-to-date 判定の3段階にする。`os.Create` のような returned-handle API が coverage 境界を持つことは README の注意として示し、デモ本体は coverage が明確な `os.WriteFile` に寄せる。

### 05-record-replay-testing

`task.Output` の結果で分岐する task を record/replay し、subprocessを実行せずに control flow を再現できることを示す。pure helper test と zuru behavior test を混ぜないため、`taskfile_test.go` では intrinsic を直接呼ばない。fixture は `testdata/zuru/default.trace.jsonl` に置き、再生成コマンドと secret review の注意を書く。

### 06-project-layout

root example の `Taskfile.go` が sibling helper を必要とし、single-file load では失敗すること、repeated `-f` で成功することを示す。あわせて `worker/Taskfile.go` を direct execution と recursive zuru subprocess の両方で呼び、cwd が Taskfile directory 側に anchor することを確認する。ただし「わざと失敗させる」操作は README の診断用とし、default task は成功する形にする。

### 07-error-taxonomy

すべての task が成功する examples だけでは、agent-first な error contract を学べない。ここだけは意図的に失敗する task を集め、1つずつ実行する。目的は失敗を起こすことではなく、`error.kind`、exit status、`run.end.status`、dependency failure時に sibling lifecycle が閉じることを読むことである。cycle のように実行前に検出されるものと、subprocess exit status のような runtime failure を分ける。

## 置かないテーマ

- **大規模な実用プロジェクト模擬**: example が本体になり、個別機能を観測しにくい
- **ネットワークアクセスや外部サービス**: offline で再現できず、秘密情報や認証の説明が本題を隠す
- **OS 固有の cancellation 検証**: 重要な機能だが、短時間で手動実行する examples の主題にはしない。必要なら別途 integration test / experiment にする
- **全 event schema の golden file**: schema 変更時に examples だけで膨大な更新コストになる。event type と意味を示すに留める

## 実装時のルール

- example の Go file は `//go:build task` を付ける
- 生成物は各 example 内の `out/` に限定し、repository root を汚さない
- secret を使うデモは作らない。environment variable は empty default で説明に留める
- subprocess は `go` / `printf` / `sh` など一般的なものに限定し、network を使わない
- task doc comment は `zuru list` で意味が分かる English にする。README は現時点では repository 表面に合わせて English にし、設計 memo は日本語のままにする
- examples 自体は zuru の regression test replacement にしないが、実装後に `list` / `run` / dry-run / replay / tagged Go test を手動で通す

## 期待する効果

この構成により、examples は README の利用例以上・design.md の仕様以下の「実行可能な案内所」になる。新規利用者は 01 から順に進め、agent consumer は 03/05/07 を重点的に見ればよい。また将来 CLI や event schema を変えたとき、どの example がどの contract を実演しているかが matrix から追える。
