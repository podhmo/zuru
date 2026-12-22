# examples / zuru-agent-guide drift baseline

created: 2026-12-22

## 目的

[issue #111](https://github.com/podhmo/zuru/issues/111) の前提を確認し、`examples/` と `skills/zuru-agent-guide/` を作り直す前に、適切な基点コミットとそこから現在までの変更を整理する。後続の examples/guide 更新を ponytail 観点で最小差分に絞り、agent-guide については追加だけでなく削除・縮小も選ぶための evidence とする。

非目標:

- この report で `examples/` や `skills/zuru-agent-guide/` 自体を更新すること
- 全コミットの個別解説や、設計仕様の再掲
- ponytail skill を repository へ導入すること

## 結論

基点は2種類に分けて考える必要がある。

| 対象 | 実質的な baseline | 厳密な direct last touch | direct last touch から HEAD まで |
| --- | --- | --- | ---: |
| `examples/` | `8897b9450bcaf017ae3ab859c9914dcf43465ba2` (#59, 2026-12-20 22:35 JST): 実行可能な 01–07 examples を追加 | `23fd78ee34049a55cf35bd5b9e5a90eb986aa514` (#79, 2026-12-22 12:17 JST) | 38 commits |
| `skills/zuru-agent-guide/` | `13e64accf6caace964c7258b82cbfbb66c1977f8` (#52, 2026-12-20 20:11 JST): guide 圧縮。続く #54/#56 で CLI/writer contract を live surface へ移す | `3841487b8cb3ace329edae110b1620bd522016ac` (#89, 2026-12-22 12:17 JST) | 28 commits |

`examples/` と guide が現在に近い形で揃った共通基点は #59 と見るのが実用的である。HEAD は `84113bf738f1334e2245ca954d8fc5e8683c023c` (#120, 2026-12-22 22:22 JST) であり、#59 から 56 commits ある。この間に `examples/` は 4 commits、guide は 7 commits で direct に触られている（重複を除く union は 8 commits）。したがって「完全にメンテされていない」ではないが、feature 追加時の局所更新であり、全体同期ではない。

最も大きな drift は output model の変更である。stdout の ephemeral な JSONL/text/quiet 表示だけでなく、`zuru run` が persistent run record を `.zuru/runs/` に残し、`zuru show` と `zuru run --rerun-failed` がその record を読む設計になった。これに伴い schema v4、failure digest、secret/retention の運用責務が増えている。次に大きい変更は runtime contract で、host-bound package 中心の Taskfile は `go` command なしで実行できる一方、source-only stdlib、editor/type-check、`go doc` には Go toolchain 側の情報が残る。

加えて、現行 guide は冒頭で transitional layer だと宣言しており、end state は `zuru help` と `go doc github.com/podhmo/zuru/task` が十分な状態である。したがって更新レビューの第一問は「何を足すか」ではなく、「live surface が既に答える説明を guide からどれだけ削れるか」にする。不足している operational judgment だけを guide に残し、CLI/API reference の重複転記は増やさない。

examples 側の前提も同様に重要である。examples は機能網羅 catalog ではなく、要点を伝える curated examples とする。したがって review ではまず題材選びを整理し、example 同士や他 document との MECE さは求めない。詳しい説明は `zuru help` / `go doc` / README / design docs / retention guide などへ委譲してよい。新しい example を足すことだけでなく、既存 example の題材差し替え・統合・削除も候補にする。

ponytail は review 観点として使えるが、この repository や現在の session に ponytail skill は install されていない。したがって「ponytail的にレビューして」だけでは自動発火しない。リンク付きで意味を共有するか、skill を install する必要がある。意味自体は [ponytail SKILL.md](https://github.com/DietrichGebert/ponytail/blob/main/skills/ponytail/SKILL.md) の通りで、最小の完全な変更を取り、余計な抽象化や将来用コードを足さず、省いたことと risk を最後に明示する lazy senior dev mode である。docs review に写すなら「全面改訂ではなく、stale な事実と不足する中核導線だけを直し、canonical surface (`zuru help`, `go doc`, design docs) を重複転記しない」となる。

## 方法

- 対象 revision: #59 `8897b9450bcaf017ae3ab859c9914dcf43465ba2` から HEAD `84113bf738f1334e2245ca954d8fc5e8683c023c`
- `git log --reverse --format='%h %ad %s' 8897b94..HEAD`
- `git diff --stat 8897b94..HEAD -- examples skills/zuru-agent-guide`
- direct last touch は `git log -- examples` と `git log -- skills/zuru-agent-guide` で確認
- 現行 contract は [design.md](../../ja/design.md)、[decisions.md](../../ja/decisions.md)、[README.md](../../../README.md)、[run-record-migration.md](../../run-record-migration.md) と照合
- agent への影響は [E1 full matrix measurement](2026-12-22-e1-full-matrix.md) を参照
- live surface との重複は `go run ./cmd/zuru help`、`go run ./cmd/zuru help --long`、`go doc github.com/podhmo/zuru/task`、個別 symbol の `go doc github.com/podhmo/zuru/task.<name>` と照合
- ponytail の意味は linked SKILL.md を参照

## 観測

### 1. commit inventory

#59 から HEAD までの 56 commits には PR 55件と、PR番号を持たない `a5cf10b` (`refactor: go fix ./...`) が含まれる。user-facing docs に関係する分類は次の通り。

| 領域 | commits / PRs | examples/guide への意味 |
| --- | --- | --- |
| runtime / distribution | #60, #73, #75, #99, #100 | host-bound 中心なら Go-less runtime 可能。examples の「Go toolchain が必要」という説明は partial bare-binary runtime では強すぎる。editor/type-check support との区別が必要 |
| output / CLI / run record | #61, #64, #65, #66, #67, #72, #76, #77, #78, #79, #80, #89, #90, #92, #93, #94, #95, #96, #101, #104, #105, #106, #112, #114 | quiet、text format、short/long help、persistent run record、`zuru show`、`--rerun-failed`、failure digest、event schema single source、schema v4 migration、manual retention が増えた |
| task graph / delegation の検証 | #62, #63, #85, #87, #97, #98 | 現行 contract は observed execution graph と recursive zuru subprocess 寄り。formal graph visualization と static import delegation は未決または decision-ready の段階なので、examples/guide では確定仕様と調査推奨を混ぜない |
| repository surface / process | #68, #71, #81, #82, #83, #86, #91, #108, #109, #110, #117 | examples HTML site、design.md の contract 化、zuru 自体の dogfooding、experiment lifecycle、open questions/TODO 運用が増えた |
| agent measurement | #84, #88, #102, #103, #113, #115, #118, #119, #120 | run store、in-process delegation、embedded stdlib、agent evaluation case/protocol/adapter/measurement結果が揃った。guide の効果を印象ではなく measurement で見る土台ができた |

### 2. direct maintenance の履歴

`examples/` を direct に触ったのは #64, #65, #68, #79 の4件である。#68 で `08-output-formats` と HTML rendering が入り、#79 で run record projection へ追従した。guide を direct に触ったのは #61, #64, #65, #66, #79, #80, #89 の7件である。特に guide の `events-and-troubleshooting.md` には `zuru help events`、run record、`zuru show`、`--rerun-failed`、quiet mode、schema v4 に伴う consumer-facing surface の一部が既に入っている。

一方、direct last touch だけを基点にすると失うものがある。#79/#89 以降の差分はそれぞれ38/28 commitsだが、run record 導入前の古い前提が direct update で全面修正されたとは限らない。全面同期のレビュー baseline としては #59 を使う方が安全である。

### 3. 現行 examples の具体的な stale point

確認できた事実:

- [examples/README.md](../../../examples/README.md) は prerequisite に `a Go toolchain` を挙げ、`zuru list` / `zuru run` が Go source をそれを通じて resolve すると書いている。現行 contract では host-bound package 中心の実行は `go` command なしで動き、Go toolchain は source-only package、GOROOT/GOMODCACHE discovery、editor/type-check、`go doc` のための optional integration である。
- `zuru run` は成功時も `.zuru/runs/<run_id>.jsonl` を残す。しかし [01](../../../examples/01-taskfile-basics/README.md) は「no filesystem side effect」、[02](../../../examples/02-dependencies/README.md)・[06](../../../examples/06-project-layout/README.md)・[07](../../../examples/07-error-taxonomy/README.md) は「writes no files」、[04](../../../examples/04-files-dry-run/README.md) は「`out/` is the only side-effect location」、[05](../../../examples/05-record-replay-testing/README.md) は replay run は files を書かないと説明している。task 自体の副作用と zuru の run record を区別するとしても、このままでは読者が実際の filesystem diff を誤解する。
- [08-output-formats](../../../examples/08-output-formats/README.md) は run record と `zuru show` に触れているが、実行コマンド例は `zuru --format text run`、`zuru run --quiet`、失敗 run までで、`zuru show` / `--rerun-failed` の操作例はない。
- error taxonomy example は failure kind と lifecycle closureを教えるが、`run.end.failure_digest`、`zuru show last --failed`、outermost failed invocation の retry scope は扱っていない。

### 4. examples の題材選び

examples は網羅ではなく要点を伝える例なので、追加対象の機能一覧ではなく learning goal から題材を選ぶ。現行 inventory をその観点で整理すると次の通り。ここでは example 同士の MECE さを求めない。学習上必要なら event/output の話題は多少重複してよいが、詳細な仕様説明は別 document へ委譲する。

| learning goal | 現行の置き場所 | 更新方向の候補 |
| --- | --- | --- |
| first successful path、task discovery、typed invocation | `01-taskfile-basics` | 保つ。引数仕様の詳細は help へ委譲し、run record が残る点だけ shared note で補う |
| dependency composition と observed lifecycle | `02-dependencies` | 保つ。graph visualization の未決仕様は example にしない |
| subprocess、capture、event attribution | `03-commands-events` | 保つ。output format の説明とは重複してよいが、JSONL field の詳細は schema/guide へ委譲する |
| filesystem effect、dry-run、up-to-date check | `04-files-dry-run` | 保つ。run record を副作用として明示する |
| output-dependent control flow の testing、record/replay | `05-record-replay-testing` | 保つ。replay fixtureと run record の違いを短く示す |
| multi-file layout と subdirectory delegation | `06-project-layout` | 保つ。E1で難度が見えた領域なので onboarding 導線は強める一方、static import の未決仕様は教えない |
| failure diagnosis から recovery scope を決める | `07-error-taxonomy` | 新しい example を足すよりここを拡張し、`failure_digest`、`zuru show --failed`、retry scope の考え方を入れる |
| output format、quiet、run record の tradeoff | `08-output-formats` | 保つ。help の転記ではなく、realtime stdout / stored record / quiet の使い分けを実演する |
| Go-less runtime、schema migration、retention運用 | standalone example なし | 題材化しすぎない。prerequisite や shared conventions から canonical docs へ委譲する |

### 5. 現行 guide の具体的な stale / fragmented point

確認できた事実:

- guide 本体と references の一部は `zuru --help` を参照しているが、現行 contract では canonical command は `zuru help` で、`--help` / `-h` は hidden alias である。`zuru help --long` への言及は更新済みだが、`zuru --help` が [SKILL.md](../../../skills/zuru-agent-guide/SKILL.md)、[taskfiles.md](../../../skills/zuru-agent-guide/references/taskfiles.md)、[events-and-troubleshooting.md](../../../skills/zuru-agent-guide/references/events-and-troubleshooting.md) に残っている。
- `events-and-troubleshooting.md` には run record、secret、`run_record_incomplete` の説明がある。一方 [commands-and-effects.md](../../../skills/zuru-agent-guide/references/commands-and-effects.md) の secrets section は command argv/shell lineと command record fixture だけを警告し、persistent run record を明示していない。reference を用途別に読む設計なので、subprocess/secret だけを調べた agent は run record の秘密性を見落とし得る。
- guide は `zuru show` と `--rerun-failed` の存在を既に説明している。ここを全面改訂で再発明すると、README/design/go doc との重複が増える。不足しているのは主に、いつ record inspection を選び、いつ realtime stdout で十分か、manual retention と secret cleanup をどう運用するかの判断基準である。

### 6. guide の縮小候補

比較時点の live surface は `zuru help` が33行、`zuru help --long` が100行、package-level `go doc github.com/podhmo/zuru/task` が61行だった。`help --long` は output format、task selection、execution model/run record、effect tracing、command traces、composition、runtime Go dependency、API quick reference、optional Go tooling を既に説明する。package-level go doc は task shape、process termination、subprocess cancellation、dry-run/replay、testing layout を説明し、個別 symbol docs は `Deps` / `Output` / `Run` / `Sh` / `Target` / `Log` などの使い分けを持つ。

| guide の部分 | 重複する live surface | 縮小方向 |
| --- | --- | --- |
| `SKILL.md` の output format、runtime/module/editor 説明 | `help --long` の output format、runtime Go dependency、optional Go tooling | first successful path と reference routing だけ残し、事実説明は live surface へ寄せる |
| `taskfiles.md` の invocation spelling 説明 | `help --long` の task selection | 削除または「typed parameter を interface にする」一行へ縮める |
| `taskfiles.md` の output/logging 説明 | `go doc github.com/podhmo/zuru/task.Log` | 削除できる |
| `commands-and-effects.md` の `Run` / `Sh` / `RunIn` / `Output` 比較 | 個別 symbol の go doc | API 比較は削除し、observability/audit 上の注意だけ残す |
| `commands-and-effects.md` の dry-run、`task.Target`、returned-handle coverage | package go doc、`help --long` の effect/command traces | 重複説明を削り、control flow が変わる点と replay が subprocess の filesystem side effect を再現しない点だけ残す |
| `events-and-troubleshooting.md` の text/quiet/show/rerun 説明 | `help --long` の execution model/run record | command inventory の転記を削り、いつ record inspection が必要かの判断基準だけ残す |
| `events-and-troubleshooting.md` の schema/field 説明 | `zuru help events` の canonical schema | schema shape の転記を減らし、`seq` と causal span の解釈、error triage など schema から読めない意味論だけ残す |

残す価値が高いのは、help/go doc が担わない agent-specific judgment である。reference routing、error kind からの triage、`seq` と span の解釈、symptom ごとの次 action、secret/retention の運用注意が該当する。ただし secret/retention は commands/events の両方へ重複転記せず、canonical な説明場所を決めて参照に留める。

なお比較中に、`zuru help --long` の execution model に literal `\n` が表示される formatting bug を見つけた。これは guide で補うべき差ではなく canonical surface 側の bug なので TODO へ routing する。

### 7. E1 measurement から見える docs signal

確認できた事実:

- E1 full matrix では run-store condition が 33/36、stdout-only condition が 30/36 success<=3 だった。差は rerun-failed 系に集中し、run-store は 9/9、stdout-only は 6/9 だった。stdout-only の失敗 workspace には non-idempotent preparation や successful sibling の重复が残っていた。
- 成功 episode に限定すると、run-store の方が mean total tokens、zuru output bytes、duration が大きかった。record inspection は万能ではなく、失敗時や retry scope を決める場面で価値がある一方、成功時の調査 cost を増やす。
- `f-multi-file-loading` は両 condition とも全 episode 成功したが多くが attempt 2 で、mean total tokens が大きかった。`a-onboarding` でも stdout-only の失敗と大きな outlier があった。
- `d-subprocess-stderr` は hidden oracle ambiguity が判明しているため、docs gap の evidence として使えない。

これは measurement の直接結果であり、「examples/guide が悪いからだ」とはまだ言えない。ただし少なくとも、run record は「常に全部読め」ではなく「失敗の因果と retry scope を絞るために必要な分だけ読め」と教えるべき evidence にはなる。multi-file loading と onboarding は examples/guide で扱う価値がある一方、E1だけから不足箇所を断定しない方がよい。

## 解釈

ponytail 観点での最小完全更新は、全面書き換えでも追記だけでもなく次の順序になるはずである。

1. examples では題材選びを先に固定する。網羅やMECEではなく learning goal を基準にし、既存 example の統合・差し替え・削除も選ぶ。
2. canonical surface が既に答える説明を guide から削るか link に置き換える。agent-guide の end state が `zuru help` / `go doc` だけなら、同期済みの正しい文章でも重複は cost である。
3. 明確に false な事実を直す: run record による filesystem side effect、Go toolchain prerequisite、canonical `zuru help`。
4. 中核 workflow の欠損だけを足す: failure 後に `zuru show` で絞り、`--rerun-failed` または explicit task retry を選ぶ例。既存 `07` / `08` を拡張できるなら新しい example を増やさない。
5. secret/retention の責務を一貫させる: examples では cleanup/retention link、guide では command fixture と run record を同じ sensitive artifact として扱う。説明は一箇所に寄せ、他は参照にする。
6. E1 signal は判断基準へ還元する: realtime stdout、run-store、quiet/text の使い分けを書く。成功率や token 数を examples に転記しない。
7. canonical surface (`zuru help`, `go doc`, README, design docs) と重複する詳細は転記せず、運用上の落とし穴だけを guide に残す。

rejected alternatives:

- direct last touch (#79/#89) 以降だけを見る: feature-local update が反映漏れを全部直した保証がないため。
- examples/guide を全面改訂する: direct update が既に入っており、canonical docs との重複を増やすため。
- feature ごとに example を追加して網羅する: examples は要点を伝える curated examples であり、catalog ではないため。
- examples 間の重複をMECE違反として機械的に潰す: 学習導線上の重複は許容し、問題にするのは詳細仕様の重複転記だけとするため。
- guide に追記だけで同期する: transitional layer を厚くし、end state の `zuru help` / `go doc` だけで足りる状態から遠ざかるため。
- run record を常時利用する最適解として教える: E1 で成功時 cost が増えているため。
- E1 の case 別差から docs 欠陥を特定する: model sampling variance と case ambiguity があり、docs への因果は未証明なため。
- `ponytail` という語だけでレビュー手順が通じると仮定する: この repository に skill がなく、外部リンクを見ない reviewer には一意でないため。

## 残っていること

- ponytail 観点でこの report を review し、examples の題材選び、examples/guide への追加、guide からの削除・縮小を合わせた最小差分を決める。
- actionable work は `TODO.md` に「examples と zuru-agent-guide の最小差分更新」として routed した。`zuru help --long` の literal `\n` formatting bug も別 TODO に routed した。
- `d-subprocess-stderr` の case ambiguity 修正と retry observability は既存 TODO にあるため、この report では重複登録しない。
- 実際に examples/guide を更新する際は、HTML capture に影響する examples 変更なら `sh scripts/examples-html.sh`、guide 変更なら内容が `zuru help --long` / `go doc` と重複しすぎないことを確認する。
