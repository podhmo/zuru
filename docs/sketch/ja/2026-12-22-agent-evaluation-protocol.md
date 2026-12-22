# E1 agent measurement protocol

created: 2026-12-22

## 目的

run store、failure context selection、MCP などの surface が agent の debugging performance を改善するかを、byte 数の印象ではなく同じ条件の成功率・総 token・試行回数で比較する。ここでは `experiments/agent-evaluation` の A–I case set に対する測定手順を固定する。

## 固定条件

- case set は `experiments/agent-evaluation/cases/` を使い、A–I の全 case を省略しない。結果には case set を含む git revision を記録する
- 比較 condition 間で、case、model、agent adapter、system prompt、tool permission、attempt limit、timeout、episode 数を揃える
- attempt limit は 3 とする。attempt は「agent が workspace を inspect/edit し、hidden oracle を実行する」1回の loop とする
- episode 数は case/condition/model ごとに3とする。episode ごとに initial workspace の fresh copy を使う。attempt 内で失敗した場合は同じ workspace state を保持し、agent は前回の編集を踏まえて修復してよい
- oracle は solution overlay を agent に見せず実行する。失敗 feedback には check name、exit code、check が出した stdout/stderr を含めてよいが、solution file、`stdout_contains` の expected secret、後続 check そのものは見せない
- timeout は attempt 10 分、episode 20 分とする。timeout、agent infrastructure error、token usage を取得できない episode は token 比較から除外し、成功率の分母には含める

## 比較 condition

run store の効果を測る pre/post 比較では、少なくとも次の2 condition を同じ model/adapter で実行する。

| condition | agent が使える surface | 目的 |
| --- | --- | --- |
| `stdout-only` | `zuru run` / `zuru list` の stdout。`zuru show` と `.zuru/runs` の direct read は禁止 | run store 前の情報量 baseline |
| `run-store` | stdout に加えて `zuru show` と stored run record を利用可能 | run store による failure investigation |

binary は評価対象の pre/post revision ごとに固定し、結果へ exact revision と build flags を記録する。run store 導入前後で unrelated bug fix が混入する場合は、closest merge parent / merge commit の pair を選び、その revision差を結果 metadata に残す。MCP を測る場合は `run-store` を control、`run-store+mcp` を treatment として同じ protocol を使う。

agent adapter は prompt を case から変えず、condition による差は利用許可 surface と環境変数だけにする。adapter 自体の system prompt も condition 間で同一とし、表面名だけを変数化する。

## 成功と試行回数

- attempt は全 check が pass した時点で成功とする。部分的な check pass を成功に混ぜない
- `attempts_to_success` は成功した attempt number とする。3回で成功しなければ null とする
- primary metric は `success@1`、`success<=3`、成功 episode の mean `attempts_to_success`、episode ごとの total tokens、wall clock とする
- episode token は成功・失敗に関わらず、その episode の全 attempt、validation feedback、agent が使った tool wrapper の input/output を合計する
- byte 数は補助指標とし、agent context に実際に注入された zuru output bytes を測る。artifact の総 bytes は proxy にしかならないため、実測できない場合は token/byte comparison に使わない

## metrics schema

adapter は episode ごとに少なくとも次の JSON を出力する。`total_tokens` は provider/API が返す値を使い、byte 数からの近似で埋めない。provider が input/output だけを返す場合は `total_tokens` を空にし、token comparison から除外する。

```json
{
  "schema_version": 1,
  "case": "c-dependency-failure",
  "matrix": "C",
  "condition": "run-store",
  "model": "example-model",
  "episode": 1,
  "success": true,
  "attempts_to_success": 2,
  "attempts": 2,
  "input_tokens": 0,
  "output_tokens": 0,
  "cached_input_tokens": 0,
  "total_tokens": 0,
  "zuru_output_bytes_in_context": 0,
  "oracle_feedback_bytes_in_context": 0,
  "duration_ms": 0,
  "zuru_revision": "",
  "agent_adapter_revision": "",
  "case_set_revision": ""
}
```

## 集計

case × condition × episode の raw rows を保存し、summary は後から再計算できるようにする。比較 report には少なくとも次を出す。

| surface | case/model/attempt limit | success@1 | success<=3 | mean attempts to success | mean total tokens |
| --- | --- | ---: | ---: | ---: | ---: |

mean total tokens は成功 episode だけでなく失敗 episode も含める。token が欠損した episode は token mean から除外し、件数を併記する。byte 数は token の代理にせず、agent context に入った zuru output の実測だけを比較する。

## 解釈上の注意

この protocol は product surface の因果効果を測るものであり、zuru の正しさそのものを測るものではない。agent が task を間違って解釈した場合も評価対象の UX signal として扱い、oracle を緩めない。一方、case 自体の ambiguity が dominant な場合は case prompt を revisioned case set として直し、新旧の結果を混ぜない。

## 残っていること

- rerun-failed selection の専用 case を追加する
- 実際の agent adapter を実装し、provider token usage と context injection bytes をこの schema で出す
