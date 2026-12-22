# E1 Sarashina smoke measurement

created: 2026-12-22

## 目的

`experiments/agent-evaluation` の concrete provider adapter が、Sarashina API を使って `stdout-only` / `run-store` の measurement row を実際に生成できるかを確認する。full matrix による surface 効果の因果推定は今回の対象外とする。

## 結論

OpenAI-compatible adapter と Sarashina API の組み合わせで、provider-reported token usage と zuru output bytes を含む row を両 condition で取得できた。`c-dependency-failure` の 1 episode smoke では、両 condition とも 1 attempt で成功した。

ただし case 1件・episode 1件だけなので、run store の効果や token/byte/duration の差について結論は出せない。特に `stdout-only` の方が total tokens と zuru output bytes は大きかったが、n=1 の noise として扱う。

Sarashina API は日本国外からのアクセスを 403 で拒否する。Devin VM の US egress からは API key 有無にかかわらず 403 だったが、日本国内 network の local machine からは 200 で measurement できた。

## 方法

- zuru revision / adapter revision / case set revision: `b73c4f86160c1e566ea2589110e7d9a2df959f96`
- model: `sarashina3.2-mini-thinking`
- `E1_REASONING_EFFORT`: `medium`
- case: `c-dependency-failure`
- episodes: 1
- adapter: `experiments/agent-evaluation/openaiadapter`
- execution machine: macOS arm64、Go 1.27.5、日本国内 network（観測時は Tokyo / KDDI）
- raw rows: [rows-run-store.json](../../../experiments/agent-evaluation/results/2026-12-22-sarashina-smoke/rows-run-store.json), [rows-stdout-only.json](../../../experiments/agent-evaluation/results/2026-12-22-sarashina-smoke/rows-stdout-only.json)

API key は local machine の file に平文保存せず、ephemeral RSA key で暗号化して転送し、measurement subprocess の環境変数にだけ注入した。実行コマンドの形状は次の通り。

```sh
E1_REASONING_EFFORT=medium ./with_sarashina_key.py ./experiments/agent-evaluation/agent-evaluation-bin \
  -zuru /tmp/zuru-e1-measurement/zuru-bin \
  -cases /tmp/zuru-e1-measurement/experiments/agent-evaluation/cases \
  -agent /tmp/zuru-e1-measurement/e1-openai-adapter \
  -model sarashina3.2-mini-thinking \
  -case c-dependency-failure \
  -episodes 1 \
  -condition <run-store|stdout-only> \
  -adapter-revision b73c4f86160c1e566ea2589110e7d9a2df959f96 \
  -work /tmp/zuru-e1-measurement/work \
  -out /tmp/zuru-e1-measurement/results/smoke-<condition>.json
```

## 観測

| condition | success | attempts_to_success | input tokens | output tokens | total tokens | zuru output bytes | duration |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| run-store | yes | 1 | 30539 | 2073 | 32612 | 11229 | 36.167s |
| stdout-only | yes | 1 | 35102 | 1648 | 36750 | 14591 | 24.769s |

`cached_input_tokens` は Sarashina の `prompt_tokens_details` が null だったため未測定のまま null になった。`oracle_feedback_bytes_in_context` は両 condition とも最初の attempt で成功したため 0 だった。

最小 API request では `reasoning` field が返り、adapter がこれを tool round-trip で保持することを unit testでも確認している。429 は今回の smoke では発生しなかった。

## 解釈

adapter contract と Sarashina API の互換性は確認できた。一方、この smoke は measurement protocol の full matrix ではなく、case selection も1件だけなので、surface 間の差分は reference 値であって効果量ではない。

run-store で zuru output bytes が小さかったのは、`zuru show` / stored record によって必要な failure context を選択的に読めた可能性がある。逆に output tokens と duration は run-store の方が大きく、investigation depth や model sampling の影響を分離できない。full matrix で episode を重ねるまでは因果解釈しない。

Devin VM 上で直接 measurement する案は Sarashina の地域制限で rejected とする。pi-lab #30 の知見にあった `content` plain string 制約、encrypted `reasoning` round-trip、`Retry-After` retry は adapter へ反映済みである。

## 残っていること

- protocol どおりの full matrix measurement（A–I 全 12 cases × 2 conditions × 3 episodes）を日本国内 network から実行する
- 429 / rate limit が dominant になる場合は measurement 時間への影響を分けて記録する
- `cached_input_tokens` は Sarashina が返さない限り token comparison から除外する
