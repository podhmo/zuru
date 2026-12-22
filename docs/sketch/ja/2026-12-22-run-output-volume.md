# run 出力量の計測

## 目的

代表的な run について、full JSONL run record、terminal summary、`zuru show --failed`、quiet failure output のバイト数とトークン数を比較する。agent context efficiency の判断材料を、手作業の印象ではなく再実行可能な計測として残す。

非目標:

- tokenizer を zuru の contract にすること
- 全 workload を代表する統計を取ること

## 結論

`zuru show --failed` は単純な command failure では full JSONL の約40%まで削減できるが、parallel dependency failure では約90%にしかならなかった。失敗した caller task の subtree に成功した sibling の output が含まれるためである。terminal `run.end` summary と quiet failure output はどちらも数%から20%程度に小さいが、詳細な stdout/stderr を調べる入口としては `show --failed` が必要である。

failure digest size boundary では、1行512 bytes・serialized array 8192 bytesの cap を採用した。長い stderr 行に対する digest surface は10,407 bytesから1,221 bytes、48個の parallel failure では10,654 bytesから8,146 bytesへ減り、小さな失敗は200–400 bytes程度のままだった。failure-context selection の比較では、失敗 leaf subtree + ancestor identity-only selection が noisy parallel failure で `show --failed` を31,324 bytesから11,848 bytesへ減らし、cause stderr を保ちながら成功 sibling output を除外できることを確認した。

不確実性: 対象は6つの小さな synthetic / example workload であり、stream chunking により byte 数は実行ごとに多少変わり得る。token count は OpenAI 系モデルで使われる `cl100k_base` の相場を示すもので、すべての agent model の正確な値ではない。

## 方法

対象 revision はこのブランチの working tree。Go は `go1.27.1`、計測バイナリは次で作った。

```sh
go build -o /tmp/zuru-current ./cmd/zuru
(cd experiments/run-output-volume && go run . /tmp/zuru-current)
```

計測 program は `experiments/run-output-volume/` にある。6つの case を一時 directory に作り、zuru を実行し、`.zuru/runs` に残った full event stream、terminal `run.end` line、`zuru show -f <taskfile> last --failed`、同じ run の `--quiet` stdout を測る。token count は `github.com/pkoukk/tiktoken-go` の `cl100k_base` encoding とする。

- `success-fanout`: 3つの成功 dependency が log を出す成功 run
- `command-failure`: stdout/stderr を出して exit 7 になる単純な command failure
- `noisy-dependency-failure`: 80行の成功 sibling output と40行の stderr detail を持つ parallel dependency failure
- `large-stderr-failure`: 300行の stderr を出す単一 command failure
- `long-line-failure`: 約5KiBの改行なし stderr を1行出す単一 command failure
- `many-failures`: 48個の independent failing dependency がそれぞれ2行の stderr detail を出す parallel dependency failure

`terminal-run-end-summary` は stored run record のうち terminal `run.end` event 1行だけを取り出したものである。現行 zuru が持つ最小の machine-readable 終端 summary として測った。`failure-leaf-ancestor-selection` は production CLI ではなく、stored run record から計測 program が作る offline projection である。

## 観測

| case | surface | bytes | tokens | full record比 (tokens) |
| --- | ---: | ---: | ---: | ---: |
| success-fanout | full-jsonl-record | 8231 | 3095 | 100% |
| success-fanout | terminal-run-end-summary | 345 | 133 | 4.3% |
| success-fanout | show-failed | 0 | 0 | 0% |
| success-fanout | quiet-failure-output | 0 | 0 | 0% |
| command-failure | full-jsonl-record | 5157 | 1859 | 100% |
| command-failure | terminal-run-end-summary | 564 | 195 | 10.5% |
| command-failure | show-failed | 1995 | 744 | 40.0% |
| command-failure | quiet-failure-output | 958 | 320 | 17.2% |
| noisy-dependency-failure | full-jsonl-record | 35056 | 14184 | 100% |
| noisy-dependency-failure | terminal-run-end-summary | 742 | 247 | 1.7% |
| noisy-dependency-failure | show-failed | 31324 | 12880 | 90.8% |
| noisy-dependency-failure | quiet-failure-output | 1432 | 489 | 3.4% |


### failure digest size boundary の追加計測

failure digest cap 導入前後で `failure-digest` surface を比較した。ここでの `failure-digest` は terminal `run.end` から `failure_digest` / `failure_digest_omitted` だけを取り出した JSON object の byte 数である。before は cap 導入前の binary、after は1行512 bytes・serialized array 8192 bytesの cap を持つ binaryである。

| case | before bytes | after bytes | 観測 |
| --- | ---: | ---: | --- |
| command-failure | 219 | 219 | 小さな失敗は変わらない |
| noisy-dependency-failure | 395 | 395 | 末尾3行以内の通常失敗は変わらない |
| large-stderr-failure | 299 | 299 | 行数が多くても末尾3行制限で元々小さい |
| long-line-failure | 10,407 | 1,221 | 長い行が512 bytes + truncation markerへ制限される |
| many-failures | 10,654 | 8,146 | 48個の parallel failure で entry omission が発生し、byte budget内に収まる |

`long-line-failure` では full JSONL record も20,590 bytesから11,428 bytesへ減った。これは run record 内の terminal `run.end` が巨大な digest を複製しなくなったためであり、command output 本体の記録は変わらない。`many-failures` では digest が byte budget に達し、省略数は `failure_digest_omitted` に出る。


### failure-context selection の比較

現行 `show --failed` と、offline projection として実装した「失敗 leaf subtree + ancestor identity-only selection」を同じ run record に対して比較した。candidate は `task.end` / `cmd.end` が `status:error` の span のうち failed descendant を持たない leaf を選び、その leaf subtree は全部残す。ancestor chain については `task.start` / `task.end` の identity/lifecycle だけを残し、成功 sibling subtreeへは降りない。noisy case では candidate output に `failure detail` が残り、`noise line` を含まないことを計測 program が検査した。

| case | 現行 show --failed bytes / tokens | candidate bytes / tokens | 観測 |
| --- | ---: | ---: | --- |
| command-failure | 1,995 / 702 | 1,995 / 702 | 単一 failure では同じ |
| noisy-dependency-failure | 31,324 / 11,718 | 11,848 / 4,379 | 成功 sibling output を除き、現行の38%まで減る |
| large-stderr-failure | 72,827 / 28,186 | 72,827 / 28,186 | 成功 sibling がなければ同じ |
| long-line-failure | 7,134 / 2,369 | 7,134 / 2,369 | 成功 sibling がなければ同じ |
| many-failures | 109,568 / 41,658 | 96,538 / 36,764 | 独立 failure 本体が dominant なので削減は限定的 |

candidate は noisy case で因果調査に必要な stderr を落とさず成功 sibling output を除外できる。ただし、多数の independent failure では残すべき stderr 自体が大きいため、selection semantics だけでは agent context を小さくできない。failure digest size boundary と併用し、詳細は必要な leaf だけ追加で読む設計が必要である。

## 解釈

成功 run では `show --failed` が空になり、失敗調査専用の query として期待通りである。単純な command failure では、無関係な load event や成功 lifecycle を省くだけでも full record の40%程度になる。

一方、parallel dependency failure では `show --failed` の削減効果が小さい。現行 contract は `run.end.failure_digest` にある失敗 span とその descendant span を返す。dependency failure は caller task も failure になるため、caller の subtree に属する成功 sibling の output が descendant として入る。今回の noisy case では成功 siblingの80行が dominant で、full record の約90%が残った。

これは `show --failed` の実装バグというより、現在の「失敗 span と descendant」選択が causal failure path を表さないことの観測である。failure digest の span chain、成功 sibling subtree、失敗 leaf subtree をどう切り分けるかは product contract の判断が必要である。

terminal `run.end` は failure digest を持つため非常に小さく、agent が最初に読む summary として有効である。ただし stderr tail は数行なので、完全な因果調査には `show` が必要である。quiet failure output も小さいが、これは realtime stdout を抑制する運用の結果であり、保存済み run を後から調べる query interface ではない。追加計測を受けて、failure digest は1行512 bytes・serialized array 8192 bytesを上限とし、行切り詰めには `… [truncated]`、entry omission には `failure_digest_omitted` を使うことにした。通常の小さな失敗は数百bytesのままで、長い行と大量失敗だけが制限される。

## 残っていること

- `zuru show --failed` の選択 semantics を「すべての失敗 span と descendant」のままにするか、失敗 leaf とその ancestor chain / descendant を中心に成功 sibling subtree を除くかは open question **failure-context-selection** に記録した。
- E3 の failure digest size boundary は cap implementation、contract test、design.md / decisions.md へ反映した。failure-context selection は比較 evidence を得たが、product semantics は open question **failure-context-selection** に残す。E1/E2/E4/E5 は未実施のまま roadmap evaluation experiments に残る。
