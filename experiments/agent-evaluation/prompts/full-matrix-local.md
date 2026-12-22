# E1 full matrix local measurement prompts

created: 2026-12-22

この文書は、E1 full matrix measurement を operator の local machine から実行するときの copy-paste prompt 集です。ここにある prompt は測定を実行する coding agent / human operator への指示であり、測定対象 model に渡す case prompt ではありません。case prompt は `experiments/agent-evaluation/cases/*/case.json` のものを固定で使い、measurement 中に変更しません。

## 前提

- local machine は日本国内 network から出ること。Sarashina API は日本国外 egress では `403 Forbidden` になることが確認済みです
- Go と git が使えること
- `SARASHINA_API_KEY` は plaintext file に書かず、実行 shell の environment か secure な一時受け渡しだけで供給すること
- adapter は `OPENAI_API_KEY` を `SARASHINA_API_KEY` より先に読むため、Sarashina measurement 用 shell では `OPENAI_API_KEY` を unset すること
- `<MEASUREMENT_REF>` は測定対象の git commit または branch に置き換えること。zuru、case set、adapter を同じ revision から build します
- full matrix は 12 cases × 2 conditions × 3 episodes = 72 episodes です。rate limit retry を含め、serial 実行でも数十分以上かかる可能性があります
- 比較条件を揃えるため、parallel execution は既定にしません。API rate limit と local resource contention が measurement に混入するのを避けます

## Prompt 1: preflight と smoke

````text
あなたは私の local machine 上で zuru E1 measurement を実行する operator です。まず full matrix ではなく preflight と 2 condition smoke だけを実行してください。

目的:
- 日本国内 network から Sarashina API を使えることを確認する
- zuru binary、harness binary、OpenAI-compatible adapter binary を同じ revision から build できることを確認する
- `c-dependency-failure` 1 episode を `run-store` / `stdout-only` で実行し、raw row schema と provider-reported token usage を確認する

制約:
- Sarashina API key を plaintext file、commit、log に書かないでください。`SARASHINA_API_KEY` は実行 shell の environment から引き継ぐか、secure な一時受け渡しだけを使ってください
- case definition、oracle、solution、adapter logic、harness logic を measurement のために変更しないでください
- adapter command、`zuru` binary、cases directory、work directory、output path はすべて absolute path にしてください
- measurement 対象 revision `<MEASUREMENT_REF>` を必ず記録してください。build 前に `git status --porcelain` が空であることを確認してください

実行手順:
1. clean な作業 directory を作り、`https://github.com/podhmo/zuru.git` を clone して `<MEASUREMENT_REF>` を checkout する
2. 下の「operator command reference」の build / validation / smoke コマンドを使う
3. smoke が両 condition で 1 row ずつ出たら、success、attempts、input/output/total tokens、zuru_output_bytes_in_context、duration_ms、error の有無を報告する
4. infrastructure error、token usage 欠損、403/429 が dominant、case setup failure があれば full matrix に進まず停止する
5. smoke が measurement として成立していれば、full matrix に進んでよいかを私に確認して終了する

報告には API key や key らしき文字列を含めないでください。
````

## Prompt 2: full matrix measurement

````text
あなたは私の local machine 上で zuru E1 full matrix measurement を実行する operator です。前段の smoke が両 condition で成功していることを前提に、protocol どおりの full matrix を実行してください。

測定範囲:
- case: `experiments/agent-evaluation/cases` の A–I 全 12 cases、省略しない
- condition: `run-store` と `stdout-only`
- episodes: case/condition ごとに 3
- 合計: 72 episodes
- model: `sarashina3.2-mini-thinking`
- reasoning effort: `medium`
- adapter: 同じ revision から build した `openaiadapter`

制約:
- condition ごとに serial に実行し、parallel execution はしない
- measurement 中に case definition、oracle、solution、adapter logic、harness logic を変更しない
- `-episodes 3` を明示し、`-case` は指定しない
- 各行の `zuru_revision`、`agent_adapter_revision`、`case_set_revision` が measurement revision と一致するかを確認する。`zuru_revision` は binary build metadata から入るため、dirty tree で build しない
- harness は episode の success/failure に関わらず rows を書いた後、失敗 episode があると exit 1 を返す。exit 1 だけをもって infrastructure failure と判断しない。rows の件数と `error` field を確認する
- stdout/stderr log を condition ごとに保存する。rows だけでは再現できない infrastructure error の調査に使う
- Sarashina API key を plaintext file、commit、log、final report に書かない

実行:
1. 下の「operator command reference」の full matrix コマンドで `run-store` を実行し、36 rows あることを確認する
2. 同じ手順で `stdout-only` を実行し、36 rows あることを確認する
3. 両 condition の rows を preserving しつつ `rows-all.json` に連結し、72 rows あることを確認する
4. success count、success@1、mean attempts_to_success、total tokens 欠損件数、error 種別を condition ごとに集計して報告する
5. 途中で network outage や machine sleep があった場合は、完了分の rows を消さずに停止状態を報告する。再開方法は Prompt 3 を使う

最終報告では個別 episode の長い transcript ではなく、raw rows の path、集計値、異常、再現に必要な revision と environment を簡潔に報告してください。
````

## Prompt 3: interruption後の整理 / resume

````text
E1 full matrix measurement が中断されました。既存の artifacts を壊さずに状態を整理し、必要な再実行範囲だけを提案してください。

手順:
1. results directory にある `full-run-store.json`、`full-stdout-only.json`、condition ごとの log、smoke rows を確認する
2. JSON parse 可否、行数、case/episode/condition の組み合わせ、`error` field、token usage 欠損を集計する
3. rows が36件に満たない condition については、harness が case順・episode順に rows を出す仕様を前提に、欠けている suffix を特定する
4. 部分 rerun が必要な場合は、case/episode を推測で補完せず、measurement protocol と再現性の観点から「その condition を最初からやり直す」か「欠けた case だけを別 file で測って後で結合する」かの tradeoff を示す
5. 既に complete な rows は上書きしない。retry output は別 file名にする
6. 整理結果を私に報告し、承認なしに full matrix を最初からやり直さない

Sarashina API key は plaintext で表示・保存しないでください。
````

## operator command reference

`<ZURU_E1_ROOT>` は local machine 上の作業 directory、`<MEASUREMENT_REF>` は measurement revision に置き換えます。以下は bash/zsh 向けです。

### build と validation

```sh
export ZURU_E1_ROOT="<ZURU_E1_ROOT>"
export MEASUREMENT_REF="<MEASUREMENT_REF>"
mkdir -p "$ZURU_E1_ROOT"
git clone https://github.com/podhmo/zuru.git "$ZURU_E1_ROOT/repo"
cd "$ZURU_E1_ROOT/repo"
git checkout "$MEASUREMENT_REF"
test -z "$(git status --porcelain)"
REV="$(git rev-parse HEAD)"

mkdir -p "$ZURU_E1_ROOT/bin" "$ZURU_E1_ROOT/work" "$ZURU_E1_ROOT/results" "$ZURU_E1_ROOT/logs"
go build -o "$ZURU_E1_ROOT/bin/zuru" ./cmd/zuru
(
  cd experiments/agent-evaluation
  go build -o "$ZURU_E1_ROOT/bin/agent-evaluation" .
  go build -o "$ZURU_E1_ROOT/bin/e1-openai-adapter" ./openaiadapter
)

"$ZURU_E1_ROOT/bin/agent-evaluation" \
  -zuru "$ZURU_E1_ROOT/bin/zuru" \
  -cases "$ZURU_E1_ROOT/repo/experiments/agent-evaluation/cases" \
  -work "$ZURU_E1_ROOT/work/validation" \
  -out "$ZURU_E1_ROOT/results/validation.json" \
  >"$ZURU_E1_ROOT/logs/validation.log" 2>&1
```

### Sarashina key と smoke

key は shell history に残る直接代入ではなく、secret manager / interactive shell / secure handoff から environment に入れます。

```sh
# SARASHINA_API_KEY が environment に入っている前提。値そのものは表示しない
test -n "${SARASHINA_API_KEY:-}"
unset OPENAI_API_KEY
export E1_REASONING_EFFORT=medium

for condition in run-store stdout-only; do
  "$ZURU_E1_ROOT/bin/agent-evaluation" \
    -zuru "$ZURU_E1_ROOT/bin/zuru" \
    -cases "$ZURU_E1_ROOT/repo/experiments/agent-evaluation/cases" \
    -agent "$ZURU_E1_ROOT/bin/e1-openai-adapter" \
    -model sarashina3.2-mini-thinking \
    -case c-dependency-failure \
    -episodes 1 \
    -condition "$condition" \
    -adapter-revision "$REV" \
    -work "$ZURU_E1_ROOT/work/smoke-$condition" \
    -out "$ZURU_E1_ROOT/results/smoke-$condition.json" \
    >"$ZURU_E1_ROOT/logs/smoke-$condition.log" 2>&1
done
```

### full matrix

失敗 episode があっても rows は書かれます。そのため exit status より row count を確認します。

```sh
for condition in run-store stdout-only; do
  out="$ZURU_E1_ROOT/results/full-$condition.json"
  log="$ZURU_E1_ROOT/logs/full-$condition.log"
  set +e
  "$ZURU_E1_ROOT/bin/agent-evaluation" \
    -zuru "$ZURU_E1_ROOT/bin/zuru" \
    -cases "$ZURU_E1_ROOT/repo/experiments/agent-evaluation/cases" \
    -agent "$ZURU_E1_ROOT/bin/e1-openai-adapter" \
    -model sarashina3.2-mini-thinking \
    -episodes 3 \
    -condition "$condition" \
    -adapter-revision "$REV" \
    -work "$ZURU_E1_ROOT/work/full-$condition" \
    -out "$out" \
    >"$log" 2>&1
  status=$?
  set -e
  echo "$condition exit_status=$status"
  python3 - "$out" <<'PY'
import json
import sys

path = sys.argv[1]
rows = json.load(open(path))
if len(rows) != 36:
    raise SystemExit(f"{path}: rows={len(rows)}, want 36")
errors = sum(1 for row in rows if row.get("error"))
missing_tokens = sum(1 for row in rows if row.get("total_tokens") is None)
success = sum(1 for row in rows if row.get("success"))
print(f"{path}: rows=36 success={success} errors={errors} missing_total_tokens={missing_tokens}")
PY
done

python3 - "$ZURU_E1_ROOT/results/full-run-store.json" "$ZURU_E1_ROOT/results/full-stdout-only.json" "$ZURU_E1_ROOT/results/rows-all.json" <<'PY'
import json
import sys

rows = []
for path in sys.argv[1:3]:
    rows.extend(json.load(open(path)))
if len(rows) != 72:
    raise SystemExit(f"combined rows={len(rows)}, want 72")
with open(sys.argv[3], "w") as f:
    json.dump(rows, f, indent=2)
    f.write("\n")
print(f"wrote {sys.argv[3]}")
PY
```

## 結果整理の最小要件

- raw rows は condition ごとの file と combined file の両方を残す
- summary は raw rows から再計算できるようにし、手集計だけを残さない
- report には measurement revision、model、reasoning effort、local OS/architecture、network が日本国内だったこと、開始/終了時刻、exit status、rate limit / timeout / infrastructure error の有無を書く
- `cached_input_tokens` が null のままなら 0 扱いせず、token comparison から除外する
- 72 rows が揃っただけでは surface 効果は断言しない。case ごとの成功/失敗、attempt、token、zuru bytes、bias 要因を分けて解釈する
