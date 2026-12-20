# Taskfile test layout の比較

created: 2026-12-20

## 目的

open question `taskfile-test-layout` を検証し、Taskfile 内で test helper を書く場合に、`-tags task` を使う repo-local Go test と zuru の replay test をどう分けるかを決める。あわせて推奨 file naming、fixture layout、doctor/init/help の案内を決める。

非目標:

- zuru 本体の test framework を作ること
- editor ごとの gopls 設定配布
- record/replay fixture の encryption/redaction
- task intrinsic を compiled Go test から呼べるようにすること

## 結論

Taskfile 側テストは2層に分ける。

1. **pure helper unit test**: `taskfile_test.go` または `task_helpers_test.go` に `//go:build task` を付け、`go test -tags task ./...` で実行する。`task.*` intrinsic は直接呼ばない
2. **zuru behavior test**: task execution、dependency composition、command output に依存する分岐は `zuru run --record-commands` / `--replay-commands` でテストする。stable fixture は `testdata/zuru/*.trace.jsonl` に置く

通常の `go test` から zuru binary を起動する wrapper は初期推奨にしない。CI や開発者は zuru を直接実行する。doctor/help/agent guide はこの分離を案内する。

## 方法

実験コード: `experiments/taskfile-test-layout/`

再現条件:

- base branch: `devin/1797747200-command-replay-stdin`
- Go: `go1.27.1 linux/amd64`
- 実行日: 2026-12-20

実行:

```sh
cd experiments/taskfile-test-layout
go run .
```

fixture は application file、`//go:build task` 付き `Taskfile.go`、pure helper `renderName`、同じ build tag を持つ `taskfile_test.go`、command output に依存する `Default` task を持つ。harness は default/tags 付き Go test、intrinsic direct call、record/replay fixture layout を実行する。

## 観測

| scenario | 観測 | 解釈 |
| --- | --- | --- |
| `go test -v ./...` | exit 0、`[no test files]` | build tag により Taskfile と tagged test は default test に入らない |
| `go test -v -tags task ./...` | `TestRenderName` pass | pure helper test は tagged Go test として実行できる |
| tagged test から `task.Output` を直接 call | exit 1、`panic: minigo intrinsic` | public `task` declarations は compiled Go test 用の実行 implementation ではない |
| `--record-commands testdata/zuru/default.trace.jsonl` | exit 0 | replay fixture を `testdata/zuru` に置ける |
| `--replay-commands testdata/zuru/default.trace.jsonl` | exit 0、`replay-me` を観測 | command output dependent behavior は zuru replay で再現できる |

## 解釈

### pure helper test と task behavior test は失敗原因が違う

pure helper test は普通の Go unit test である。文字列処理、path 組み立て、条件分岐など、zuru runtime を必要としない logic を対象にする。`//go:build task` を test file にも付けるのは、Taskfile.go が同じ tag で除外されるためである。`-tags task` を付けなければ helper 自体が compile 対象に入らない。

一方、`task.Run` / `task.Output` / `task.Deps` は zuru が interpretation 時に差し替える host intrinsic である。compiled Go test から呼ぶと public stub が panic する。これを無理に Go test から実行可能にすると、zuru runtime を二重実装することになる。したがって intrinsic を使う処理は Go unit test の対象にしない。

### replay fixture は testdata だが機密情報ではないとは限らない

`testdata/zuru/*.trace.jsonl` は Go testdata として自然な layout で、zuru CLI からの相対 path も読みやすい。ただし fixture には captured stdout/stderr が verbatim で入る。secret を含むなら commit せず、commit 前に review/sanitize する。これは layout の問題ではなく artifact policy なので、guide の警告に残す。

### main prototype との比較

main の先行 prototype は `zuru doctor` / `zuru init` / help を改善し、`-tags task` の導線を入れていた。しかし test helper をどこに書くか、intrinsic direct call が panic すること、replay fixture の置き場所は未決定だった。今回の検証では prototype の導線を維持しつつ、test layout を2層に分ける。この差分は implementation を大きく変えず、doctor/help/guide の案内を補強する形で残す。

### rejected alternatives

- **Taskfile intrinsic を compiled Go test から実行可能にする**: zuru runtime semantics の二重実装になり、dedup/event/replay/cancellation を再現できない。
- **すべてを zuru replay test に寄せる**: 純粋な helper logic まで command fixture に依存し、feedback が遅い。
- **すべてを `-tags task` Go test に寄せる**: intrinsic panic を避けるために test が implementation detail に引っ張られる。
- **zuru binary起動の Go test wrapperを標準にする**: test 境界が分かりにくく、binary build、fixture更新、secret artifact の責務が `go test` に隠れる。必要な repo は個別に作ればよいが初期推奨にはしない。
- **fixture を `testdata` に置かない**: zuru/Go どちらからも見つけにくい。`testdata/zuru` は役割が明確である。

## 残っていること

- doctor/help/agent guide/design への反映はこの change に含める。
- fixture 更新 workflow (`zuru run --record-commands` の再生成手順) が実運用で不足したら、必要になった時点で TODO に分ける。
