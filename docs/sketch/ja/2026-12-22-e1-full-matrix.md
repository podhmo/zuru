# E1 full matrix measurement

created: 2026-12-22

## 目的

`run-store` condition と `stdout-only` condition で、同じ case set、model、adapter、attempt limit のもと agent の成功率・試行回数・provider-reported token usage・zuru output bytes・wall clock を比較する。

非目標:

- zuru 自体の正しさを証明すること
- MCP surface の効果を測ること
- 1回の full matrix だけから統計的に強い因果効果を主張すること
- measurement 中に case definition や adapter logic を修正すること

## 結論

protocol どおりの 12 cases × 2 conditions × 3 episodes = 72 episodes を完了できた。両 condition とも 36 rows が揃い、infrastructure error、token usage 欠損、revision 不一致はなかった。

今回の descriptive result では、run-store は success<=3 を 33/36、stdout-only を 30/36 だった。差の大半は rerun-failed 系 case に集中し、run-store は 9/9、stdout-only は 6/9 だった。stored run record を見られることは、non-idempotent preparation や successful sibling を再実行せず narrow retry scope を選ぶ用途に効いている可能性がある。

一方、token/byte 効率の結論は出せない。全 episode mean では run-store の方が total tokens と zuru output bytes を削っているように見えるが、失敗 episode は 3 attempts まで進み token/byte が大きいため、この差は主に成功 episode 数の差で説明できる。成功 episode だけに限定すると、total tokens と zuru output bytes はほぼ同じか run-store の方がわずかに大きく、duration は run-store の方が長かった。したがって「run-store は失敗回避に効く可能性があるが、成功時の調査 cost を上乗せする」というのが現時点の読み方である。

`d-subprocess-stderr` は measurement case として ambiguous であることが分かった。prompt は `generated.txt` の内容を指定していないのに hidden oracle は内容完全一致 `generated` を要求する。`generated ready` log は初期 Taskfile にある既存挙動だが、exact content は prompt や oracle feedback から導けない。この case の差は surface 効果として解釈しない。case 修正は TODO に分けた。

## 方法

- measurement revision / zuru revision / adapter revision / case set revision: `8b06e27d57f5a9917761aa4213c938b6bc38d4d4`
- model: `sarashina3.2-mini-thinking`
- reasoning effort: `medium`
- adapter: 同じ revision から build した `experiments/agent-evaluation/openaiadapter`
- case set: `experiments/agent-evaluation/cases` の全 12 cases
- episodes: case/condition ごとに 3、attempt limit 3
- 実行順: `run-store` 36 episodes を serial 実行後、`stdout-only` 36 episodes を serial 実行
- execution machine: macOS 27.2.1 arm64、Go 1.27.5 darwin/arm64
- network: egress country `JP`、region `Tokyo`
- operator command reference: [full matrix local prompts](../../../experiments/agent-evaluation/prompts/full-matrix-local.md)
- raw artifacts: [full-run-store.json](../../../experiments/agent-evaluation/results/2026-12-22-e1-full-matrix/full-run-store.json), [full-stdout-only.json](../../../experiments/agent-evaluation/results/2026-12-22-e1-full-matrix/full-stdout-only.json), [rows-all.json](../../../experiments/agent-evaluation/results/2026-12-22-e1-full-matrix/rows-all.json), [summary.json](../../../experiments/agent-evaluation/results/2026-12-22-e1-full-matrix/summary.json), [metadata.json](../../../experiments/agent-evaluation/results/2026-12-22-e1-full-matrix/metadata.json)

build は clean clone `/tmp/zuru-e1-full.G3b6mn/repo` で行い、build 前の `git status --porcelain` は空だった。solution validation は 12/12 pass だった。smoke では `c-dependency-failure` が両 condition とも 1 attempt で成功し、provider-reported token usage を取得できた。

時刻は UTC。

| phase | started | finished | exit status |
| --- | --- | --- | ---: |
| validation | 2026-12-22T09:12:19Z | 2026-12-22T09:12:20Z | 0 |
| smoke | 2026-12-22T09:12:36Z | 2026-12-22T09:13:26Z | 0 / 0 |
| full run-store | 2026-12-22T09:15:10Z | 2026-12-22T09:51:38Z | 1 |
| full stdout-only | 2026-12-22T09:51:38Z | 2026-12-22T10:27:07Z | 1 |

full matrix の exit status 1 は失敗 episode があったためであり、infrastructure failure ではない。condition ごとの stdout/stderr log は artifact に保存したが、今回は空だった。

## 観測

### condition 全体

`success@1` は 1 attempt 目で成功した episode、`success<=3` は attempt limit 内で成功した episode。`mean attempts_to_success` は成功 episode だけの平均、token/byte は失敗 episodeも含む全 episode mean である。

| condition | rows | success@1 | success<=3 | mean attempts_to_success | mean total tokens | missing total tokens | mean zuru bytes | mean duration | error rows |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| run-store | 36 | 29/36 (80.6%) | 33/36 (91.7%) | 1.12 | 77,555.4 | 0 | 14,401.1 | 60.8s | 0 |
| stdout-only | 36 | 28/36 (77.8%) | 30/36 (83.3%) | 1.07 | 92,775.5 | 0 | 17,227.1 | 59.2s | 0 |

total token sum は run-store 2,791,993、stdout-only 3,339,918。zuru output byte sum は run-store 518,441、stdout-only 620,177。`cached_input_tokens` は Sarashina が返さず、72/72 rows で null だったため token comparison には使っていない。

成功 episode だけに限定すると次の通りで、全 episode mean の差よりはるかに小さい、または逆向きである。

| condition | successful episodes | mean total tokens | median total tokens | mean zuru bytes | median zuru bytes | mean duration |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| run-store | 33 | 64,305.0 | 36,468 | 12,036.2 | 8,227 | 51.1s |
| stdout-only | 30 | 60,779.7 | 35,884.5 | 12,014.1 | 8,043.5 | 40.8s |

失敗 episode だけでは、run-store は 3 episodes / mean total tokens 223,309、stdout-only は 6 episodes / mean total tokens 252,754.5 だった。

### case 別

case 表記は `success@1 / success<=3 / episodes` とする。

| case | run-store success | stdout-only success | run-store mean tokens | stdout-only mean tokens | run-store mean zuru bytes | stdout-only mean zuru bytes |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| a-onboarding | 2 / 3 / 3 | 2 / 2 / 3 | 174,372 | 259,980 | 20,108.7 | 33,599.7 |
| b-typed-invocation | 3 / 3 / 3 | 3 / 3 / 3 | 48,308 | 46,356.3 | 9,079 | 7,143 |
| c-dependency-failure | 3 / 3 / 3 | 3 / 3 / 3 | 38,929 | 41,541.7 | 11,466.7 | 11,496.7 |
| d-subprocess-stderr | 0 / 0 / 3 | 1 / 1 / 3 | 223,309 | 216,535 | 40,416 | 40,273 |
| e-filesystem-effect | 3 / 3 / 3 | 3 / 3 / 3 | 48,859.3 | 35,655.7 | 5,778.7 | 4,943 |
| f-multi-file-loading | 0 / 3 / 3 | 1 / 3 / 3 | 218,693.7 | 233,035.7 | 31,885 | 34,919.7 |
| g-observability-attribution | 3 / 3 / 3 | 3 / 3 / 3 | 20,912.3 | 15,711.7 | 7,502.7 | 6,579 |
| h-record-replay-fixture | 3 / 3 / 3 | 3 / 3 / 3 | 14,432 | 20,839.7 | 4,219.3 | 5,747.7 |
| h-rerun-failed-child-selection | 3 / 3 / 3 | 2 / 2 / 3 | 48,048.3 | 57,769.3 | 10,461.7 | 15,646 |
| h-rerun-failed-parent-scope | 3 / 3 / 3 | 2 / 2 / 3 | 41,007.3 | 72,937 | 12,301.3 | 19,025 |
| h-rerun-failed-successful-sibling | 3 / 3 / 3 | 2 / 2 / 3 | 35,528 | 90,427.7 | 11,566.3 | 19,310.3 |
| i-lifecycle-sibling | 3 / 3 / 3 | 3 / 3 / 3 | 18,265.3 | 22,516.3 | 8,028.3 | 8,042.7 |

失敗 episode の分布:

- run-store: `d-subprocess-stderr` episodes 1–3
- stdout-only: `a-onboarding` episode 2、`d-subprocess-stderr` episodes 2–3、`h-rerun-failed-child-selection` episode 3、`h-rerun-failed-parent-scope` episode 3、`h-rerun-failed-successful-sibling` episode 3

rerun-failed 系だけを見ると、run-store は 9/9 success@1、stdout-only は 6/9 success@1 だった。成功 episode に限定すると run-store の方が mean total tokens は 41,527.9 対 32,095.2、mean zuru output bytes は 11,443.1 対 8,649.5、mean duration は 35.3s 対 28.1s と高かった。つまりこの領域でも run-store は無料ではなく、成功しない episode を減らす代わりに成功時の調査 cost が増えている。

stdout-only の rerun-failed 失敗 workspace では、non-idempotent side effect の重复が残っていた。例えば `h-rerun-failed-child-selection` episode 3 は `prepare-count.txt` が 2 lines、`child-attempts.txt` が 5 lines、`h-rerun-failed-successful-sibling` episode 3 は `sibling-count.txt` が 3 lines、`child-attempts.txt` が 6 lines だった。run-store の同 case 成功 workspace では、期待どおり preparation/sibling が 1 回、child/parent retry が 2 回に留まっていた。

### sensitivity と case validity

`d-subprocess-stderr` を除くと、run-store は 33/33、stdout-only は 29/33 success<=3 だった。ただし成功 episode mean total tokens は run-store 64,305.0、stdout-only 58,748.3 であり、run-store の token 削減は success rate 差の影響を受けている。

`d-subprocess-stderr` の oracle 失敗は surface 差ではなく case ambiguity として扱う。複数の失敗 workspace で agent は `generated.txt` を `generated content` など自然な内容で生成していたが、hidden oracle は exact content `generated` を要求した。prompt からはこの内容を導けず、oracle feedback も expected content を開示しないため、attempt を重ねても合理的に修正できない。`generated ready` log 自体は初期 Taskfile に見える既存挙動なので、ここでの根本問題は exact content の under-specification である。

rate limit や timeout を原因とする episode error はなかった。ただし adapter は transient retry を metrics に記録しないため、内部で retry された transient 429/5xx があったかどうかは rows からは判定できない。少なくとも 429/5xx が dominant で measurement を壊した形跡はない。

## 解釈

run-store の最有力な効果候補は、過去 run の attribution を見て narrow retry scope を選べることである。特に rerun-failed 系では、stdout-only の失敗が non-idempotent preparation や successful sibling の重复として残っており、run-store 側では期待回数に留まっていた。これは byte 数の印象ではなく oracle で観測された差である。

一方、run-store は成功 episode 当たりの token/byte/duration を削らなかった。全 episode mean で run-store が軽いのは、失敗 episode が少ないためである。product surface として価値があっても、成功時に record inspection cost を払う設計なら、provider cost の総量は task 失敗率が高い状況でだけ下がる可能性がある。

今回の効果量は noise を含む。episodes は case/condition ごとに 3 だけで、model sampling の分散が大きい。例えば `a-onboarding` では stdout-only episode 2 が zuru と無関係な API shape を書いて失敗し、run-store episode 1 は成功したが 477,058 tokens を使った。こうした outlier が mean を大きく動かす。さらに condition は run-store を先、stdout-only を後に実行しており、時間帯や provider 状態の差が混入し得る。provider cache hit は `cached_input_tokens` null のため観測できない。

`f-multi-file-loading` は両 condition とも全 episode 成功したが、多くは attempt 2 で、mean total tokens が 218,693.7 / 233,035.7 と大きかった。この case は surface 差というより、初回 attempt で multi-file loading を正確に直す難度または agent guidance の問題として別途見る必要がある。

次の解釈は rejected とする。

- 「72 rows 揃ったので run-store の token 削減効果が証明された」: 成功 episode conditional では削減が消えるため採らない
- 「run-store は常に高速」: 成功 episode mean/median duration は stdout-only より長いため採らない
- 「`d-subprocess-stderr` で stdout-only が優れている」: hidden oracle ambiguity が dominant なため採らない
- 「stdout-only の H 系失敗は episode 3 に集中したので時間経過効果である」: 可能性はあるが、workspace には narrow retry を外した具体的副作用が残っており、時刻効果と分離できないため断定しない

## 残っていること

actionable work は TODO.md に routed した。

- `d-subprocess-stderr` case の prompt/oracle ambiguity を直し、修正後の case set revision で再測定する。新旧 rows は混ぜない
- transient retry count や rate limit wait time を metrics に残せるかを検討し、429/5xx の measurement 混入を rows から読めるようにする
- case set を修正した後、同じ model/reasoning effort で full matrix を再実行する。H 系以外も含めて success rate 差と成功時 cost の tradeoff を見る
- `cached_input_tokens` は Sarashina が返さない限り token comparison から除外する
- MCP surface の採否は、この run-store evidence と成功時 cost を踏えて別途判断する
