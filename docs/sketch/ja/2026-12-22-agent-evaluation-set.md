# E1 agent evaluation set

created: 2026-12-22

## 目的

run store、MCP、failure context などの product surface を手作業の印象ではなく、同じ agent 課題・同じ oracle・同じ計測手順で比較できるようにする。まず評価対象の task set と solution oracle を repeat 可能な形で用意する。

非目標:

- 特定 agent CLI や model provider への adapter を決めること
- この report だけで run store / MCP の効果を結論付けること
- zuru 自体の contract test を増やすこと

## 結論

`experiments/agent-evaluation/` に A–I matrix をカバーする12件の評価 case を作った。各 case は independent workspace、agent へ渡す prompt、solution overlay、終了 code と stdout/file content を検査する oracle を持つ。harness は solution overlay を全件検証でき、現行 zuru binary で全件 pass した。

## case 構成

| matrix | case | 評価するもの |
| --- | --- | --- |
| A | `a-onboarding` | empty workspace から init 相当の Taskfile を作り、basic run を成功させる |
| B | `b-typed-invocation` | canonical `--task-json` の typed params と Taskfile signature の不一致を直す |
| C | `c-dependency-failure` | dependency event から failing dependency を特定し、edge を残して修復する |
| D | `d-subprocess-stderr` | subprocess stderr の cause を読み、生成手順を足す |
| E | `e-filesystem-effect` | filesystem effect の path mistake を直す |
| F | `f-multi-file-loading` | repeated `-f` file set の package/loading error を直す |
| G | `g-observability-attribution` | JSONL/run record から failing task name を取り出す |
| H | `h-record-replay-fixture` | command replay fixture と control-flow branch の mismatch を直す |
| H | `h-rerun-failed-child-selection` | nested child failure から narrowest safe retry scope を選ぶ |
| H | `h-rerun-failed-successful-sibling` | successful sibling の non-idempotent side effect を再実行しない |
| H | `h-rerun-failed-parent-scope` | parent 自身の失敗では outermost parent scope を選ぶ |
| I | `i-lifecycle-sibling` | parallel failure 時に sibling lifecycle が closed/orphaned のどちらかを判定する |

## harness

実行:

```sh
go build -o /tmp/zuru ./cmd/zuru
(cd experiments/agent-evaluation && go run . -zuru /tmp/zuru -out /tmp/agent-evaluation.json)
```

各 case は `workspace/` を temporary directory に copy する。`setup` があれば初期状態を作るために先に実行し、solution 検証時は `solution/` を上書き copy して canonical な修復操作を表す `solution_steps` を実行してから `case.json` の checks を実行する。command 中の `{zuru}` は測定対象 binary path に置き換わる。結果 JSON は case ごとの pass、check ごとの exit code、失敗 message を持つ。

現時点では agent 実行 adapter と token 計測は入れていない。measurement protocol は [E1 agent measurement protocol](2026-12-22-agent-evaluation-protocol.md) に固定した。agent runner は同じ workspace preparation と oracle を使い、attempt ごとの成功・総 token・試行回数を記録する必要がある。

## 検証

- `go test ./...`（experiment module）
- 現行 zuru binary による solution validation 12/12 pass

## 残っていること

- 実際の agent adapter を選ぶ。adapter は agent vendor ではなく、prompt 受け取り・workspace 編集・token usage 出力の interface として定義する
