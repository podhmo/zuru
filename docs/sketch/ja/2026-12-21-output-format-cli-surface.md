# output format CLI surface の調査

## 目的

`ZURU_REPORT_FORMAT=text` に対応するコマンドラインオプションの命名と配置を決める。比較対象は代表的な CLI の output format surface とする。

非目標:

- text rendering の詳細な typography を決めること
- template や query による任意整形機能を決めること
- JSONL schema 自体の変更

## 結論

canonical flag は `--format jsonl|text` とする。`ZURU_REPORT_FORMAT=jsonl|text` も使え、explicit な CLI flag を environment variable より優先する。`--format` は command の前後どちらにも書ける。短 option と alias は追加しない。

`--output` は AWS / kubectl 系では representation、build / transfer tool 系では output destination を意味し得るため採用しない。GitHub CLI の `--json` / `--jq` / `--template` 型は JSON 加工 surface であり、zuru の fixed enum には過剰と判断した。Docker の `--format` は template も受けるが、representation selection の意味では使われている。zuru では template を受けず、fixed enum に限定する。

## 方法

2026-12-21 に次の公開 document を参照した。

- [AWS CLI output formats](https://docs.aws.amazon.com/cli/latest/userguide/cli-usage-output-format.html)
- [kubectl Quick Reference: formatting output](https://kubernetes.io/docs/reference/kubectl/quick-reference/)
- [Docker format command and log output](https://docs.docker.com/engine/cli/formatting/)
- [GitHub CLI formatting](https://cli.github.com/manual/gh_help_formatting)
- [CLI Agent Spec REQ-O-001](https://cli-agent-spec.github.io/requirements/o-001-output-format-flag/)

## 観測

| tool / document | surface | 意味 |
| --- | --- | --- |
| AWS CLI | `--output json|yaml|yaml-stream|text|table|off`、config、env var | representation selection。CLI flag は env var を override する |
| kubectl | `-o` / `--output` | representation selection。`json`、`yaml`、`wide`、template 系を含む |
| Docker | `--format` | output representation。`table`、`json`、Go template を受ける |
| GitHub CLI | `--json`、必要に応じて `--jq` / `--template` | JSON 化と JSON 加工。単純な fixed enum の選択ではない |
| CLI Agent Spec | `--format` | representation selection の canonical flag とし、`--output` は destination path に reserve する方針 |

## 解釈

zuru は agent-first で default JSONL を維持するため、format flag は頻繁に使う人間向け近道ではなく、明確な opt-in surface にしたい。一方、environment variable と flag名を無理に対応させるより、CLI では representation selection を示す一般的な `--format` にしたほうが discovery がよい。

`--output` はクラウド系 CLI との互換性では有力だが、zuru は build tool / task runner に近く、`--output` を output destination と読む利用者もいる。`--format` は Docker のように template と結び付く文脈もあるが、zuru が値域を `jsonl|text` に限定し、help に固定値を明記すれば誤用を防げる。`--json` は default が既に JSONL なので選択肢として意味を持たない。

## 残っていること

実装作業はこの調査に続いて完了した。判断は [decisions.md](../../ja/decisions.md)「human text report format and plain help」、現在仕様は [design.md](../../ja/design.md) §8 に反映した。未解決 question と追加 TODO はない。

検証:

```sh
go test ./...
go vet ./...
```
