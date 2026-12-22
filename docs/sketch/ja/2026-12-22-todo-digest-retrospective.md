# TODO digestion で見つかった不備と迂回

## 目的

TODO.md 消化と open questions 調査の途中で発生した不備、fixture 上の落とし穴、運用面の迂回を後から追えるように記録する。ここでは修正済みの問題と未修正の問題を分け、未修正で actionable なものは `TODO.md` へ送る。

この report は retrospective evidence であり、新しい仕様や design decision ではない。open question の採否、E1 agent adapter implementation、minigo upstream hook implementation はここでは行わない。

## 結論

実装上の大きな不備は [PR #95](https://github.com/podhmo/zuru/pull/95)、#100、#101、#104 で修正済みである。一方、2026-12-22 時点でも次の未修正項目が残っている。

1. `zuru run --help` / `zuru run -h` が hidden help alias ではなく JSONL usage error になる
2. agent evaluation harness が同じ `-work` directory を再実行すると dirty workspace を引き継ぐ
3. `docs/ja/design.md` の run record retention 文に句点漏れがある
4. minigo filesystem effect hook / file facade は upstream 未提供で、zuru 側の selected package-level patch は interim のまま
5. E1 agent adapter は未実装で、provider reported token usage を使った measurement はまだできない

## 方法

対象 revision は stack top `632a1da14d770a44f9cb7068208f1524f539770b` (`chore: TODO archiveをGCする`)。主要な確認は次の通り。

```sh
go build -o /tmp/zuru ./cmd/zuru
/tmp/zuru --help
/tmp/zuru run --help
```

`zuru run --help` は exit status 2 で、`unknown flag --help` の JSONL `error` event を返した。agent evaluation harness の dirty workspace は次のように同じ `-work` を2回使って確認した。

```sh
go build -o /tmp/zuru ./cmd/zuru
(cd experiments/agent-evaluation && go run . -zuru /tmp/zuru \
  -case h-rerun-failed-successful-sibling -work /tmp/agent-work -out /tmp/one.json)
(cd experiments/agent-evaluation && go run . -zuru /tmp/zuru \
  -case h-rerun-failed-successful-sibling -work /tmp/agent-work -out /tmp/two.json)
```

1回目は pass、2回目は initial state が既に成功しているため `initial-failing-run` が `exit=0 want=1` で fail した。

## 観測

### 修正済みの不備

| area | 発生した不備 | 解消 |
| --- | --- | --- |
| failure digest | byte budget を厳密に超える case と、digest 省略時に `show --failed` が stored failures へ fallback しない case があった | [PR #95](https://github.com/podhmo/zuru/pull/95) |
| doctor | import scan が Go toolchain を起動する、file set 全体を見ない、host-bound import の `go` command dependency説明が弱い、internal host bindings を判定に含めない問題があった | [PR #100](https://github.com/podhmo/zuru/pull/100) |
| cancellation/rerun | interrupted sibling が rerun-failed selection に入る問題があった | [PR #101](https://github.com/podhmo/zuru/pull/101) |
| agent evaluation harness | solution overlay を setup より先に適用し、setup が broken initial state を作れない case があった | [PR #104](https://github.com/podhmo/zuru/pull/104) |
| evaluation case C | `task.Deps` は parallel なので write/read ordering が race した | fixture を `task.SerialDeps` に修正 |
| evaluation fixtures | generator 経由で Go string literal の `\n` が実 newline に潰れ parse error になった | fixture を escaped Go source として書き直し |

### 未修正の不備・制限

| item | 観測 | 影響 |
| --- | --- | --- |
| run subcommand help | `zuru --help` は plain text で exit 0、`zuru run --help` は JSONL usage errorで exit 2 | design の hidden alias と subcommand-scoped help の範囲が利用者から見えない |
| harness `-work` | 同じ `-work` を再利用すると前回の `.zuru/runs`、count file、修復後 file が残る | flaky/rerun-failed case が deterministic initial state から始まらない |
| design typo | `対象外とする v0.1.0 の retention` と文が接続している | retention policy の責務が読みにくい |
| filesystem effects | returned handle coverage の final owner である minigo hook/facade は upstream 未提供 | zuru は selected package-level mutator coverage の interim patch を維持する必要がある |
| agent measurement | generic adapter がなく、この環境の利用可能な secret にも LLM/provider API key がなかった | token usage を使った MCP/run-store comparison を開始できない |

### minigo関連の仕分け

今回のTODO消化とopen questions調査で、minigoの新規 correctness bug は再現しなかった。zuru側から見えたupstream依存は主に既存issueか、既に判断済みの制約だった。

| item | 状態 | 今回の扱い |
| --- | --- | --- |
| builtin `print` / `println` capture ([#1566](https://github.com/podhmo/minigo/issues/1566)) | closed | 既存の修正済み issue |
| engine-controlled stderr ([#1567](https://github.com/podhmo/minigo/issues/1567)) | open | zuruのembedder-side facadeで成立するため immediate blocker ではない |
| output execution identity ([#1568](https://github.com/podhmo/minigo/issues/1568)) | closed | zuruのoutput attributionで利用済み |
| logical load/init tracing hook ([#1569](https://github.com/podhmo/minigo/issues/1569)) | open | deferred observability scopeとして既に判断済み |
| filesystem effect interception hook ([#1570](https://github.com/podhmo/minigo/issues/1570)) | open | zuruのfile facade migrationが待っている既存のupstream design gap |
| int64 conversion width ([PR #1575](https://github.com/podhmo/minigo/pull/1575)) | merged | 既存の修正済み defect |
| Go command runtime dependency ([#1578](https://github.com/podhmo/minigo/issues/1578)) | closed | zuruはpartial bare-binary runtime contract側を確認した |

新たに明確化したのは correctness bug ではなく設計制約である。`resolve.Resolver` / `GoScanResolver` は package を real filesystem directory/file list として返し、embedded FSを直接渡す抽象はない。また `NewEngine` は default resolver constructionを行い、`WithResolver` はその後の置き換えである。zuruが curated embedded stdlib を選ぶ場合のupstream integration costにはなるが、v0.1.0ではreadable GOROOT requirementを残す推奨なので、現時点ではminigo issueではなくzuru側の調査 evidenceに留める。

### 運用面の迂回・制限

- lower stack branch に commit を足した後、upper branch の local ancestry には自動で入らず、最終的に podhmo が force-push で stack branch を linearize した。GitHub stack 自体は成立していたが、local verification と追加差分作成では旧 ancestry を見る危険があった。
- [PR #104](https://github.com/podhmo/zuru/pull/104) の Devin Review manual trigger が HTTP 402 (`trial_expired_no_balance`) になり、[PR #102](https://github.com/podhmo/zuru/pull/102)–[PR #108](https://github.com/podhmo/zuru/pull/108) では当時 completed review がなかった。最終的な stack status では全 PR の checks は SUCCESS だったが、manual review trigger は使えなかった。
- bare binary check は Docker/Alpine を使う Linux-only validation で、macOS/Windows artifact の runtime boundary はこの check では検証していない。これは仕様上の限定であり、今回の failure ではない。
- `task.Deps` の parallel execution は zuru の仕様であり、case C の race は zuru bug ではなく fixture bug だった。

## 解釈

修正済みの不備は主に review/fix cycle と solution validation で捕捉できた。残っているもののうち、run subcommand help、harness `-work`、design typo は zuru repository 内で直接修正できる。filesystem hook と E1 adapter はどちらも大きめの implementation または upstream coordination が必要なので、今回の retrospective では修正せず既存/新規 TODO に残す。

`zuru run --help` については、implementation を plain text help に寄せるか、design の hidden alias を top-level invocation に限定すると明確化するかのどちらかが必要である。利用者が subcommand 後ろに `--help` を置くのは一般的なので、単なる誤用として無視しない。

harness `-work` の問題は validation harness 固有であり、zuru の rerun-failed semantics の反証ではない。ただし measurement adapter implementation 前に直さないと、episode ごとの fresh workspace という measurement protocol を破る。

## 残っていること

actionable な残件は `TODO.md` に記録した。

- `run` subcommand でも help alias を受理するか、design の alias scope を明確化する
- agent evaluation harness の `-work` reuse を fresh workspace にする
- `docs/ja/design.md` の run record retention 文を修正する
- minigo filesystem effect hook / file facade へ移行する（既存 TODO、upstream待ち）
- E1 agent adapter を実装する（既存 TODO）
