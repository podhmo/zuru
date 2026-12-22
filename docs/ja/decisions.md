# Decisions

この文書は zuru の永続的な設計判断と、その判断に至った理由・検証結果を記録する。現在の要求仕様は [design.md](design.md)、未解決の論点は [open-questions.md](open-questions.md)、解決済み open questions の履歴は [open-questions-archive.md](open-questions-archive.md) を読む。

## 記録の粒度

- 1項目は「決定」「理由」「影響」を持ち、必要に応じて「証拠」を持つ
- 判断が変わった場合は古い項目を消さず、新しい項目から supersede する
- 実験の詳細は `docs/sketch/ja/` に残し、ここには結論とリンクだけを書く
- open question が解決しただけではここに転記しない。解決済み entry は [open-questions-archive.md](open-questions-archive.md) に移し、複数の問いをまたぐ判断や archive だけでは意図が分かりにくい判断だけをここに書く

## 2026-12-22: run record retention/deletion policy

**決定:** v0.1.0 では run record の retention/deletion を manual とし、zuru は保持期間または容量上限による自動削除を行わない。保存場所は Taskfile directory 配下の `.zuru/runs`、使用量確認は `du` / `find`、削除は実行中 process がないことを operator が確認した上で terminal `run.end` を含む complete record だけを対象にする。incomplete record は実行中または crash/interruption の evidence なので age だけで消さない。project 側 rule がない場合の運用初期値は、30日経過した complete record から削除し、`.zuru/runs` が512 MiBを超えたら rule を見直すこととするが、zuru はこの値を enforce しない。

**理由:** run record は audit、failure investigation、`--rerun-failed` の入力であり、古さや容量だけでは価値を判定できない。一方で output verbatim と secret を含み得るため、zuru が内容を見て機密性を判断することもできない。record lock がない現状で background/implicit deletion を入れると、実行中や参照予定の record を壊す risk の方が大きい。

**影響:** 運用手順は `docs/ja/run-record-retention.md` を canonical とする。将来 prune surface を追加する場合でも explicit command、事前 dry-run/list、complete/incomplete 区別を gate とし、run 時の暗黙削除は行わない。

## 2026-12-22: cancellation-aware failure retry acceptance criteria

**決定:** fail-fast cancellation や task timeout を再検討するときの共通受け入れ条件を次の通りに固定する。第一に、causal failure と interrupted sibling を区別する。自分の error / timeout で終わった task・command は `status:error` と local error object を持ち、他の failure や cancellation policy によって中断された sibling は `status:cancelled` と cancellation error object を持つ。第二に、開始した `task` / `cmd` span は exact に一度だけ local outcome で閉じ、orphan subprocess を残さない。第三に、`run.end.failure_digest` には causal failure だけを入れ、interrupted sibling を混ぜない。timeout した task 自体は causal failure なので digest に入るが、その timeout や fail-fast policy によって中断された sibling は入らない。第四に、`--rerun-failed` は `status:error` の outermost task だけを選び、cancelled span だけの record からは task を再実行しない。causal failure と cancelled sibling が混ざる record でも cancelled sibling を independent failure として扱わない。第五に、これらの区別は dependency fail-fast と task timeout で同じ event representation を使う。

**理由:** fail-fast prototype が抱えていた問題は subprocess を止めること自体ではなく、sibling task の local outcome が先に失敗した dependency の error で上書きされることだった。wrong attribution は failure digest、`show --failed`、`--rerun-failed` へそのまま伝播し、中断された sibling を失敗した仕事として再実行させる。timeout でも「時間切れになった本人」と「その結果中断された sibling」は別 outcome なので、同じ分類を先に固定しないと feature ごとに retry semantics がずれる。

**影響:** 現行の graceful drain では dependency failure による sibling interruption が発生しないため、この条件は将来の fail-fast / timeout implementation gate である。run cancellation では cancelled span が failure digest と rerun-failed 対象から外れることを contract test で維持する。minigo upstream の cancellation API を評価するときは、速度や process termination だけでなく、この outcome 区別が event stream に表現できるかを受け入れ条件にする。

**証拠:** [parallel dependency failure semantics の比較](../sketch/ja/2026-12-20-dependency-failure-semantics.md)、[`TestCancellationClosesDependencyTaskAsCancelled`](../../cmd/zuru/dependency_test.go)

## 2026-12-22: runtime Go toolchain contract review gate

**決定:** 現在の supported runtime scope は partial bare-binary runtime とする。task API、host-bound stdlib package、local module source、local replace、populated module cache を使う Taskfile は `go` command なしで解釈できる。source-only stdlib package は readable な GOROOT、external module source は local source または populated module cache を必要とし、zuru は module download を行わない。`zuru doctor` では Go command 不在を runtime error ではなく tooling warning として扱い、Taskfile の direct import を host-bound / source-only stdlib / module-local source に分けて runtime source artifact の必要性を診断する。Go 非依存化を source-only stdlib へ拡大するかどうかは、v0.1.0 release artifact を作るまでに決める。判断入力は E2 の embedded payload cost、embedded resolver implementation cost、対象 package policy、E1 で観測する agent 利用上の必要性とし、release artifact の static linking 要否とは独立に決める。

**理由:** host-bound-only Taskfile はすでに Go command なしで動き、これを unsupported とすると実装と contract が矛盾する。一方、任意の source-only stdlib を binary に埋め込むと `net/http` のような package では数 MB 級の cost になるため、全範囲の Go 非依存化を実装コストなしに約束できない。runtime source artifact の要件と libc/dynamic loader の要件は別の境界なので、配布 linking policy と混ぜると診断も release 検査も曖昧になる。

**影響:** Go command 不在でも host-bound-only task の成功は contract test で保証し、source-only stdlib import は explicit な load failure にする。`zuru doctor` の Go 不在は `warn` のままとし、error にしない。embedded stdlib や full self-contained interpreter distribution を採用しない限り、source-only stdlib を使う Taskfile の Go-less 実行は supported scope に入らない。

**証拠:** [bare binary exploration run2](../sketch/ja/2026-12-20-bare-binary-exploration-run2.md)、[embedded stdlib 見積もり](../sketch/ja/2026-12-22-embedded-stdlib-estimate.md)、[`TestRunWithoutGoToolchain`](../../cmd/zuru/load_test.go)、[`TestRunWithoutGoToolchainSourceOnlyImportFails`](../../cmd/zuru/load_test.go)

## 2026-12-22: failure digest size boundary

**決定:** `run.end.failure_digest` は complete failure log ではなく terminal summary とし、`stderr_tail` の1行 payload を最大512 bytes、serialized digest array を最大8192 bytesに制限する。行の切り詰めは UTF-8 boundary を壊さず `… [truncated]` を付ける。entry が digest byte budget に収まらない場合は完了順の先頭から残し、省略数を `failure_digest_omitted` に入れる。省略後の詳細調査は full run record / `zuru show` に委譲する。

**理由:** failure digest は dependency failure の cause を小さく示すための surface であり、長い stderr 行や大量の independent failure をそのまま複製すると terminal summary が full record に近い大きさになる。E3 の計測では、1行約5KiBの stderr では digest が10,407 bytes、48個の parallel failure では10,654 bytesになり、agent が最初に読む summary として大きすぎた。一方、通常の command failure では200–400 bytes程度なので、8KiB budget は通常の因果情報を残しつつ異常系だけを切り詰められる。

**影響:** `failure_digest` は lossless artifact ではなく、full record が canonical な詳細 source である。machine consumer は `failure_digest_omitted` と `… [truncated]` を incomplete summary の明示 signal として扱える。`stderr_tail` の末尾3行制限と parent span chain への伝播は維持する。schema には additive な `failure_digest_omitted` を追加する。

**証拠:** [run 出力量の計測](../sketch/ja/2026-12-22-run-output-volume.md)

## 2026-12-22: opt-in fail-fast dependency cancellation is upstream-blocked

**決定:** parallel dependency failure の fail-fast cancellation は現時点では zuru 側の opt-in feature としても実装しない。signal cancellation 用の subprocess tree termination は dependency failure policy に機械的には再利用できるが、それだけでは sibling script goroutine を task-local error attribution を保って止められない。minigo upstream に fatal error propagation と分離された task/process cancellation API が入り、cancelled sibling の `task.end` / `cmd.end` を正しい local outcome として閉じられるようになってから再検討する。

**理由:** fail-fast prototype では process group kill と command cancellation により shell/direct subprocess を約216msで終えられたが、`SlowDep` の `task.end` error message が自分の cancelled command ではなく先に失敗した dependency の command error に上書きされた。速度のために wrong attribution を出すと、zuru の observability contract を壊す。partial write を rollback できない trusted task code を中断する意味も限定的なので、誤った event streamを出す opt-inを提供しない。

**影響:** graceful drain は引き続き唯一の dependency failure semantics であり、default と opt-in の分岐は設けない。subprocess tree cancellation は SIGINT/SIGTERM など run cancellation 専用の mechanism として維持する。fail-fast を再開するときは zuru 側の scheduling flag ではなく、minigo の cancellation/error attribution design から始める。task timeout を設計する場合も同じ attribution 要件を引き継ぐ。

**証拠:** [parallel dependency failure semantics の比較](../sketch/ja/2026-12-20-dependency-failure-semantics.md)

## 2026-12-22: experiments have an explicit lifecycle

**決定:** `experiments/` には active な module だけを残す。experiment は active / promoted / archived の lifecycle を持ち、結果が product behavior や contract test に移ったものは promoted、採用せず終了したものは archived とする。promoted / archived になった module は削除し、evidence は sketch report へのリンクだけを `experiments/README.md` に残す。削除済み experiment の正確な再現が必要な場合は git history から回復する。

**理由:** experiment module を結果確定後もすべて compile し続けると、upstream API 変更や依存更新の保守対象が増え、active な roadmap 検証と一回きりの spike を区別できない。一方、module を残さないと evidence だけでは再現方法が分かりにくいため、終了時に sketch report へのリンクを index へ残す。

**影響:** repository validation は active experiment だけを対象にする。新しい experiment を足す場合は live TODO / roadmap / open question に結び付け、結果確定時に promoted / archived へ移す。過去の experiment の記録は git history と sketch report を参照する。

## 2026-12-22: design.md is the current contract

**決定:** `docs/ja/design.md` は時点ごとの implementation plan や upstream 待ちの進捗ではなく、現在の consumer-facing contract だけを書く。interim implementation の位置付け、upstream issue への追随方針、未実装 scope、段階的な実装計画は design.md に残さず、永続的な判断は decisions.md、actionable な残作業は TODO.md、未決事項は open questions、検証の経緯は sketch report に置く。過去の実装段階や初期リスク一覧は、現在も有効な contract として各 section に統合済みのものを除いて design.md から削除する。

**理由:** design.md に foundation や初期版といった時点状態が残ると、読み手は現在保証される contract と過去の移行メモを区別できない。upstream hook 待ちの実装位置や将来の移行先は consumer contract ではなく、変更時に仕様本文を再解釈する原因になる。

**影響:** design.md は保証する surface と保証しない boundary を現在形で書く。upstream の不足に由来する limitation は contract 上の boundary として残してよいが、その改善手続きや upstream issue の状態は書かない。実装順序や完了済みの段階を確認する必要がある場合は TODO archive と sketch report を参照する。

**証拠:** [roadmap issue #69](https://github.com/podhmo/zuru/issues/69)

## 2026-12-22: rerun-failed failure boundary

**決定:** `zuru run --rerun-failed run_id|last` は source run record を新しい run record 作成前に読み、`status:error` で終わった task invocation のうち failed ancestor task を持たない outermost task だけを explicit task として元の完了順に再実行する。引数は `task.start.data.args` の canonical JSON array から復元する。dependency の dedup key は process 内の function identity を含むため、別 process の rerun で portable な identity として使わない。`-f` 未指定なら source record の file set を復元し、明示された `-f` は override とする。positional task や `--task-json` との併用は usage error、失敗がない場合は runner や command recorder を初期化しない no-op success、incomplete record や terminal `run.end` を持たない record は rerun refusal とする。

**理由:** dependency が失敗すると caller task も通常 failure になるため、すべての failed span を独立に再起動すると同じ依存仕事を重複実行し得る。outermost failed task を選ぶと task body と dependency graph の文脈を保ち、並行する独立した failure はそれぞれ残せる。一方で、過去 run の dependency 完了状態や副作用を安全に復元する mechanism はないため、failed leaf だけを実行して caller の後続処理を省略するより、明示した failure boundary ごと再実行する方が一貫している。`task.F` の bound args は canonical event で復元できるが、dedup key 自体は新 process で同じ function を指せない。

**影響:** 選択された task は fresh な dependency dedup state で実行され、過去 run で成功した dependency も必要なら再実行される。これは output cache ではなく failure boundary の再実行である。task 名や signature が変わっている場合は実行前に usage error とし、一部だけを実行しない。rerun 自体は通常の run record を残す。

**証拠:** [roadmap issue #69](https://github.com/podhmo/zuru/issues/69)、[`TestRerunFailedRestoresCanonicalTaskArgs`](../../cmd/zuru/main_test.go)、[`TestRerunFailedSelectsOuterFailedTask`](../../cmd/zuru/main_test.go)、[`TestRerunFailedWithoutFailuresRunsNoTasks`](../../cmd/zuru/main_test.go)

## 2026-12-22: output formats are run-record projections

**決定:** `zuru run` における jsonl / text / quiet の違いは、記録内容ではなく同じ full JSONL event stream の見せ方の違いとする。persistent run record に一度だけ streaming mirror し、default JSONL stdout はその raw projection、text format は lossy rendering、quiet mode は failure diagnostics だけを残す filtering とする。失敗時だけの temporary diagnostic log mirror は廃止する。text format の失敗時 terminal rendering には `run_record_path` を出し、詳細調査は `zuru show` に統一する。`diagnostic_log_path` / `diagnostic_log_incomplete` の削除に伴い event schema version は 4 とする。これは 2026-12-21 の text format diagnostic mirror と quiet diagnostic mirror のうち run 実行に関する部分を supersede する。CLI usage error、list、doctor、init、version は引き続き run record を作らない。

**理由:** persistent run record が成功・失敗のどちらでも full event stream を保持するようになったため、同じ内容を OS temporary directory の diagnostic log に二重保存する必要がなくなった。recording を一箇所にすると、output format ごとの特例、cleanup 条件、write failure handling、`diagnostic_log_path` / `diagnostic_log_incomplete` の schema surface を減らせる。agent も人間も、失敗後の調査入口を `zuru show` に統一できる。

**影響:** text / quiet の失敗 run では temporary diagnostic log ではなく `.zuru/runs/<run_id>.jsonl` を参照する。run record は persistent かつ owner-only permission で、`.zuru/runs/.gitignore` により default では git に入らない。usage error や非 run command は record を作らないため、それらの text output は lossy なままである。machine consumer は引き続き default JSONL を使い、text rendering を parse しない。

**証拠:** [roadmap issue #69](https://github.com/podhmo/zuru/issues/69)、[`TestQuietRunRecordKeepsSuppressedEvents`](../../cmd/zuru/main_test.go)、[`TestQuietTextRunKeepsFullRunRecord`](../../cmd/zuru/main_test.go)、[`TestTextRunKeepsFullRunRecordOnFailure`](../../cmd/zuru/main_test.go)、[`TestTextRunKeepsRunRecordOnSuccess`](../../cmd/zuru/main_test.go)

## 2026-12-22: zuru show filtering contract

**決定:** `zuru show` は run record を読む query command であり、新しい run、run record、diagnostic log を作らない。default JSONL output は stored event の元の行を順序通りに返す。`--task X` は task name が一致したすべての invocation span と descendant span を選び、`--failed` は `run.end.failure_digest` にある失敗 span と descendant span を選ぶ。filter 指定時は global な `run.start` / `run.end` / `error` event を合成せず、matching span と descendant output だけを返す。selector 省略時は `last` とし、`.zuru/runs` 内の最新 modification time の record を選ぶ。`--format text` では同じ選択結果を lossy rendering する。query/usage failure は standalone な `error` event を返し、`run.start` / `run.end` envelope を作らない。

**理由:** issue #69 の primary consumer は agent であり、失敗調査時に無関係な task output や成功 span を context に入れないことが目的である。stored event の raw line を返せば query が event schema を変更せず、record を canonical source として保てる。filter 済み output は新しい実行の event stream ではないため、terminal `run.end` を偽造しない。`run.end.failure_digest` は query entrypoint でもあるため、失敗 span を stream 末尾まで再走査しなくても復元できる。

**影響:** filter 済み JSONL は seq が飛び、global envelope event を持たない projection である。complete event stream が必要な machine consumer は filter なしの `zuru show` を使う。`--failed` は失敗 task の descendant context を含むため、失敗 command の stderr だけでなく、その task に属する関連出力も返る。run record がない場合や record が壊れている場合は query error になる。diagnostic log は query source にしない。

**証拠:** [roadmap issue #69](https://github.com/podhmo/zuru/issues/69)、[`TestShowOutputsStoredRun`](../../cmd/zuru/main_test.go)、[`TestShowFailedSelectsFailureSpans`](../../cmd/zuru/main_test.go)、[`TestShowTaskFiltersSelectedTask`](../../cmd/zuru/main_test.go)、[`TestShowFailedOnSuccessfulRunOutputsNothing`](../../cmd/zuru/main_test.go)

## 2026-12-22: persistent run records

**決定:** `zuru run` は option parsing に成功した invocation の full JSONL event stream を Taskfile directory 配下の `.zuru/runs/<run_id>.jsonl` に保存する。stdout format が JSONL、text、quiet のいずれでも同じ record を streaming mirror し、成功時にも残す。terminal `run.end` event の `run_record_path` に absolute path を入れ、write failure では `run_record_incomplete:true` を入れて、他の failure がなければ exit status 3 にする。`.zuru/runs/.gitignore` を自動作成し、default では git に入らないようにする。directory/file は owner-only permission で作る。`list`、help、version、doctor、init、CLI usage error は record を作らない。diagnostic log は引き続き failure-focused な temporary artifact であり、persistent run record とは分ける。

**理由:** stdout を consume しなかった run を後から調べられるようにし、将来の `show`、failure digest、failure-only rerun の入力を stdout rendering とは独立した lossless artifact に置くため。memory buffering では大きな command/script output に耐えられないため、実行中から file へ streaming する。text/quiet 用の temporary diagnostic mirror だけでは成功 run が残らず、queryable run history の土台にならない。

**影響:** run record は command/script output を verbatim に含み secret を含み得る sensitive artifact である。project ごとの `.zuru/runs` に蓄積するため、利用者は必要に応じて cleanup する。run record は command replay fixture ではなく、`--record-commands` / `--replay-commands` の形式とは別物である。stdout の realtime event contract は変えない。

**証拠:** [roadmap issue #69](https://github.com/podhmo/zuru/issues/69)、[`TestRunStoresFullEventStream`](../../cmd/zuru/main_test.go)、[`TestQuietRunRecordKeepsSuppressedEvents`](../../cmd/zuru/main_test.go)、[`TestRunRecordWriteFailureIsReported`](../../cmd/zuru/main_test.go)

## 2026-12-21: examples HTML は GitHub Pages artifact deploy で公開する

**決定:** `examples/` の static HTML site は repository に生成物を commit せず、`main` への push 時に workflow が `scripts/examples-html.sh` を実行して Pages artifact として deploy する。renderer は Markdown/static-site dependency を持たない `internal/tool/examplesite` とし、README、source、curated command capture から生成する。capture は人間向けに `ZURU_REPORT_FORMAT=text` を使うが、machine-readable contract の canonical form は JSONL のままとする。custom domain、versioned archive、external static hosting dependency は持たない。

**理由:** examples は実行して観測することが主な学習経路なので、source だけでなく実行結果を並べた方が読者が event の意味を判断しやすい。一方、JSONL をそのまま掲載すると envelope や metadata が多く、人間が流れを読みにくい。text capture は lossy presentation に過ぎないため、README と examples 側の JSONL-first contract を置き換えない。生成 HTML を commit しないのは、実行結果や絶対 path 相当の表現が変わるたびに review noise が出るためである。

**影響:** `examples/**` に加え、capture 対象の CLI/runtime (`cmd/**`、`internal/**`、`task/**`) や dependency version (`go.mod`、`go.sum`)、`scripts/examples-html.sh`、workflow の変更が Pages を更新する。GitHub Pages の初回有効化は `GITHUB_TOKEN` から行えないため、repository settings で source を `GitHub Actions` にする一度だけの設定が必要である。site 上の transient timestamp、run ID、temporary path は読みやすさのために normalized representation とし、byte-for-byte の raw log ではない。

**証拠:** [`scripts/examples-html.sh`](../../scripts/examples-html.sh)、[`internal/tool/examplesite`](../../internal/tool/examplesite/)、[examples workflow](../../.github/workflows/examples-pages.yml)

## 2026-12-21: canonical help/version command display

**決定:** `zuru help` / `zuru version` を canonical command として usage に表示する。`--help` / `-h` / `--version` は conventional alias として受理するが hidden alias とし、help や README などの canonical usage には表示しない。short help の Output format 節は default JSONL、text selection、flag precedence に絞り、diagnostic log などの詳細は long help に委ねる。

**理由:** conventional flag の互換性は残しつつ、alias まで canonical usage に並べると初回 help が長くなり、案内する入口が分散する。Output format も short help で詳細仕様まで出すと、最優先の task invocation より説明量が大きくなる。

**影響:** alias を使った invocation は従来通り動くが、docs/help は canonical command を案内する。diagnostic log の保持条件や write failure などの詳細は long help と `design.md` を参照する。

**証拠:** [`TestShortHelpPointsToLongHelp`](../../cmd/zuru/main_test.go)、[`TestConventionalHelpAndVersionFlags`](../../cmd/zuru/main_test.go)

## 2026-12-21: runtime Go independence is roadmap

**決定:** ビルド済み zuru binary の runtime から Go toolchain dependency をなくすことは roadmap として扱い、現状の supported contract にしない。README、help、doctor では「runtime に Go は不要」と断定しない。これは 2026-12-20 の「bare binary runtime boundary」の初期 contract 表現を supersede する。

**理由:** host-bound package 中心の narrow case は Go toolchain なしでも動くが、source-only stdlib package、external module source、source-interpreted type constructor など runtime dependency は残っている。利用者が一般の Taskfile で Go 不要と読める表現は現状に合わない。

**影響:** user-facing docs は現在必要な source/tooling 条件だけを示す。dependency 除去の target は `TODO.md` の roadmap で追跡し、upstream minigo の対応と検証が揃った時点で contract を再定義する。module-less Taskfile や host binding の narrow behavior は否定しないが、一般化して宣伝しない。

**証拠:** [`TestRunWithoutGoToolchain`](../../cmd/zuru/main_test.go)、[minigo#1580](https://github.com/podhmo/minigo/issues/1580)、[bare binary exploration run2](../sketch/ja/2026-12-20-bare-binary-exploration-run2.md)

## 2026-12-21: text format diagnostic mirror

**決定:** text format を使う invocation でも、quiet mode と同じく full JSONL event stream を OS temporary directory の diagnostic log に mirror する。成功時は削除し、失敗・usage error・cancellation 時は保持して terminal `run.end` の `diagnostic_log_path` に出す。default JSONL mode では stdout 自体が lossless なので mirror しない。help は event stream を作らない例外のままとする。diagnostic log は command replay fixture ではなく、`--record-commands` / `--replay-commands` の形式とは分ける。これは「human text report format and plain help」の quiet diagnostic log 限定を拡張する。

**理由:** non-quiet text mode の stdout は人間向け rendering であり、envelope、span、timestamp、duration、load metadata、成功時 end event などを落とす。quiet mode だけが full JSONL を保持する設計だと、interactive text mode で失敗したときに最も必要な診断情報を後から回復できない。explicit opt-in だけでは失敗前に指定していない場合に間に合わないため、text format では quiet と同じ一時 file mirror を自動化する。memory buffering せず file mirror にするのは、command/script output が大きくなり得るためである。

**影響:** text format の invocation は成功時にも一時 file を作成し、正常終了時に削除する。SIGKILL や host crash では残り得る。log には command/script output が verbatim で含まれ secret を含み得るため sensitive artifact として扱う。作成・書き込みに失敗した場合は lossless diagnostics を保証できないので internal error として報告し、他の failure がなければ exit status 3 にする。stdout の text rendering contract は変えず、machine consumer は引き続き default JSONL を使う。

**証拠:** [`TestTextRunKeepsJSONLDiagnosticLogOnFailure`](../../cmd/zuru/main_test.go)、[`TestTextRunDeletesDiagnosticLogOnSuccess`](../../cmd/zuru/main_test.go)、[`TestNonQuietJSONLRunDoesNotCreateDiagnosticLog`](../../cmd/zuru/main_test.go)、[`TestTextUsageErrorKeepsJSONLDiagnosticLog`](../../cmd/zuru/main_test.go)

## 2026-12-21: short and long help split

**決定:** `zuru help` / `--help` / `-h` は compact overview とし、usage、output format、task selection までを表示する。`Execution model` 以降の詳細は `zuru help --long` にだけ表示し、short help は `--long` への導線を示す。`--detail` alias は設けない。

**理由:** plain text help は人間が直接読む surface なので、machine-readable event と違って全詳細を毎回出すと初回表示が長すぎる。一方、execution model、effect tracing、command replay、composition、runtime boundary、API inventory は operational semantics の入口として必要である。`--long` と `--detail` のどちらでも表現できるが、拡張表示であることが名前から分かり、利用者が最初に挙げた `--long` を canonical にする。alias を増やすと discovery と document の記述が分かれる。

**影響:** short help だけでは dry-run/replay、quiet diagnostics、subdirectory composition、runtime boundary、Taskfile API quick reference を読めない。これらを必要とする人と agent は `zuru help --long` を使う。`zuru help` が plain text で event stream を作らない例外仕様は変えない。

**証拠:** [`TestShortHelpPointsToLongHelp`](../../cmd/zuru/main_test.go)、[`TestLongHelpDocumentsTraceAndCompositionContracts`](../../cmd/zuru/main_test.go)

## 2026-12-21: human text report format and plain help

**決定:** operational output の default は JSONL のままとし、人間向け表示は opt-in の text report format にする。選択 surface は global flag `--format jsonl|text` と environment variable `ZURU_REPORT_FORMAT=jsonl|text` とし、explicit な CLI flag を environment variable より優先する。`--format` は command の前後どちらにも書ける。`zuru help` / `--help` / `-h` は event stream を作らず、常に plain text だけを出す。text format は presentation convenience であり、envelope、span、schema version、全 metadata の再現性を持たない。quiet diagnostic log は stdout format に関係なく full JSONL のままとする。この判断は 2026-12-19 の「human-readable rendering は主出力に混ぜない」を、opt-in rendering を認める形で supersede する。

**理由:** zuru の canonical contract は agent が consume する typed event stream だが、interactive use で lifecycle metadata や envelope まで JSONLのまま読む必要はない。CLI naming は用途が representation selection なので `--format` を canonical にする。`--output` は AWS / kubectl 系では format、build / transfer tool 系では output destination を意味し、意味が分かれる。GitHub CLI の `--json` / `--jq` / `--template` 型は JSON 加工 surface が中心で、zuru の fixed enum (`jsonl` / `text`) には過剰である。Docker の `--format` は template も受けるが、少なくとも format 選択の意味で使われており、zuruでは fixed enum に限定する。alias を増やさず、env var 名と旗名を無理に一致させるよりも一般的な CLI surface を優先する。help は machine-readable event の primary output ではなく、人間が直接読む例外 surface とする。

**影響:** machine consumer は default JSONL を使い、text rendering を parseしない。`help` event は発行されず、help command は `run.start` / `run.end` invariant の例外になる。`version`、usage error、list、run、doctor、init は default JSONLを維持する。text modeでも command/script output と error は時系列で読めるようにし、quiet failure では diagnostic log path を plain text に残す。

**証拠:** [output format CLI surface の調査](../sketch/ja/2026-12-21-output-format-cli-surface.md)、[`TestTextOutputFormatRun`](../../cmd/zuru/main_test.go)、[`TestTextOutputFormatListFromEnvironment`](../../cmd/zuru/main_test.go)、[`TestQuietTextRunKeepsJSONLDiagnosticLog`](../../cmd/zuru/main_test.go)、[AWS CLI output formats](https://docs.aws.amazon.com/cli/latest/userguide/cli-usage-output-format.html)、[kubectl output formats](https://kubernetes.io/docs/reference/kubectl/quick-reference/)、[Docker `--format`](https://docs.docker.com/engine/cli/formatting/)、[GitHub CLI formatting](https://cli.github.com/manual/gh_help_formatting)

## 2026-12-21: quiet run mode

**決定:** `zuru run --quiet` / `-q` は、観測用 event stream を consume しない実行向けの opt-in suppression mode とする。stdout から routine lifecycle、load、script output、command output、log、effect event を落とし、成功時は stdout に何も出さない。ただし full JSONL event stream は OS temporary directory の diagnostic log file に mirror し、成功時は削除、失敗・usage error・cancellation 時は保持する。保持した path は terminal `run.end` event の `data.diagnostic_log_path` に入れる。`list` / `help` / `version` / `doctor` / `init` には適用しない。

**理由:** JSONL-first output は agent observability の中心要件だが、jq などで event を読む必要がない side-effect-only の実行では、成功時の metadata や routine output 自体が console / agent context を汚染する。一方、suppressed output を完全に破棄すると、quiet run が失敗したときに原因調査へ必要な command/script output まで失われる。失敗時に stdout へ replay すると大量出力で context 汚染が戻るため、失敗時は file path だけを残す。

**影響:** quiet mode は stdout の complete stream invariant の明示的な opt-out だが、失敗時の full event stream は diagnostic log から回復できる。interactive debugging、record/replay の検証、realtime machine consumer では default mode を使う。diagnostic log は command/script output を verbatim に含み secret を含み得る sensitive artifact なので、共有や cleanup は利用者の責務とする。SIGKILL や host crash では成功 run の log も残り得る。diagnostic log への write error は `kind:"internal"` で報告し、他の failure がない場合は exit status 3 にする。欠損した log は `diagnostic_log_incomplete:true` で区別する。event schema version は変えず、filtering/mirroring は CLI behavior の追加として扱う。

**証拠:** [`TestQuietRunSuppressesSuccessfulOutput`](../../cmd/zuru/main_test.go)、[`TestQuietRunKeepsFailureDiagnostics`](../../cmd/zuru/main_test.go)、[`TestQuietDiagnosticWriteFailureIsReported`](../../cmd/zuru/main_test.go)

## 2026-12-21: dependency graph correlation metadata

**決定:** dependency graph consumer が event stream から nested DAG を復元できるよう、`dep.edge.data` に bound `args` を追加し、dependency `task.start.data` にも dedup `key` を additive field として持たせる。event schema version は additive change の方針に従って変更しない。`key` は run 内の correlation と dedup identity のための opaque value であり、run 間で stable な identifier や presentation label にしない。

**理由:** parameterized dependency では同じ task 名を異なる args で複数回張れる。`dep.edge` だけでは child node の args が分からず、nested edge を parent span から exact な dedup node へ join する情報も不足していた。`key` は既に `dep.edge` と `task.skip` にあったが、`task.start` にないため invocation lifecycle と graph node を exact に対応付けられなかった。

**影響:** consumer は `dep.edge.key` を dependency node identity、`task.start.key` をその node の lifecycle correlation に使える。`args` は visual label と parameter 区別に使える。ただし graph は static analysis ではなく observed execution graph であり、conditional branch、dry-run の output-dependent branch、failure/cancellation で現れない dependency を complete graph として扱ってはいけない。正式な graph visualization surface は未決のまま open question に残す。

**証拠:** [dependency graph の d2 可視化実験](../sketch/ja/2026-12-21-dependency-graph-d2.md)、[`TestDependencyFunctionArgsAndCycleError`](../../cmd/zuru/main_test.go)

## 2026-12-20: bare binary runtime boundary

**決定:** ビルド済み zuru binary の runtime は `go` command 常駐を前提にしない。`zuru list` / `zuru run` は task API、host-bound stdlib package、local module source、local replace、既存 module cache の source を Go toolchain なしで解釈できることを初期 contract とする。source-only stdlib package は readable な GOROOT、external module source は local source または populated module cache を必要とし、zuru は module download を行わない。bundled GOROOT artifact や完全 self-contained interpreter distribution は初期 scope にしない。upstream 側の問題は [minigo#1578](https://github.com/podhmo/minigo/issues/1578) で追跡する。

**理由:** zuru は Taskfile を compile せず interpret するため、host-bound surface が中心の task では Go toolchain が runtime dependency になる必要がない。一方、source interpretation は実 source を読むため、GOROOT や module cache が存在しない環境まで保証するには distribution artifact を大きくする必要がある。

**影響:** `go` command は GOROOT/GOMODCACHE discovery の hint と editor/type-check/`go doc`/`go test` のための optional integration に留める。source-only import の解決不能は missing runtime artifact として load error にする。release binary の static linking / libc 保障は別論点として残す。host binding が type metadata のために試す speculative source lookup の miss は、package materialization ではないため user-facing な `load.package` error にしない。

**証拠:** [bare binary exploration run2](../sketch/ja/2026-12-20-bare-binary-exploration-run2.md)、[minigo#1578](https://github.com/podhmo/minigo/issues/1578)、[`TestRunWithoutGoToolchain`](../../cmd/zuru/main_test.go)

## 2026-12-20: portable command trace working directories

**決定:** command working directory が Taskfile directory 内にある場合、record fixture には既存の absolute `dir` に加えて additive な `dir_rel` を保存する。replay では `dir_rel` を現在の Taskfile directory から復元して canonical key を作る。Taskfile directory 外の command は absolute `dir` だけを持ち、checkout-independent fixture の対象外とする。

**理由:** stable な replay fixture を `testdata` に commit すると、absolute `dir` だけでは checkout path に依存し、clone する machine や CI workspace が変わるたびに unmatched command になる。一方、既存 fixture との互換と debug 情報のため `dir` を急に削除しない。

**影響:** commit 済み fixture に使う command は Taskfile tree 内の working directory に留める。fixture の review では captured output だけでなく path 情報も確認する。`dir_rel` がない旧 fixture は従来通り absolute path で replay する。

**証拠:** [`TestCommandTraceReplayUsesPortableTaskfileRelativeDir`](../../cmd/zuru/main_test.go)、[`TestTaskfileRelativeDir`](../../internal/runner/command_trace_test.go)

## 2026-12-20: os effect patch は upstream binding の decorator にする

**決定:** zuru の selected os package-level effect patch は、upstream stdlib implementation を再実装せず、patch 前の builtin を呼ぶ decorator とする。constructor が返す file object も upstream `scriptFile` facade のまま返し、script path spelling、`Name()`、`APIType` / `UnwrapHost` semantics を保持する。例外として `os.Chdir` は zuru が virtual cwd を Taskfile directory に固定する方針と衝突し、parallel execution では process-global cwd race になるため、通常実行・dry-run の両方で unsupported effect error にする。`os.Truncate` の size conversion は [minigo#1575](https://github.com/podhmo/minigo/pull/1575) で upstream 修正済みであり、zuru 側の変換例外は持たない。

**理由:** zuru が raw host call を再実装すると、minigo upstream が既に所有する file facade を bypass し、`f.Name()` が script spelling ではなく resolved absolute path になる。同じ再実装は virtual cwd や error path spelling でも upstream semantics とずれる。effect observability の責務は開始/終了 event と dry-run policy に限定できる。

**影響:** zuru は effect event の emission と dry-run interceptionだけを所有し、filesystem behavior と numeric conversion の正準実装は minigo upstream に残す。script 内で working directory を変える必要がある場合は `os.Chdir` ではなく `task.RunIn` か明示 path を使う。upstream filesystem effect hook が入ったら decorator の event emission 部分だけを移行対象にする。

**証拠:** [`TestOpenFileReturnedHandleStillWorksWhenTraced`](../../cmd/zuru/main_test.go)、[`TestOSChdirIsUnsupported`](../../cmd/zuru/main_test.go)、[`TestTruncateLargeSizeKeepsInt64Width`](../../cmd/zuru/main_test.go)

## 2026-12-20: open question propagation metadata

**決定:** resolved open question entry には `反映:` metadata を必須とし、決定が implementation / spec-only + TODO / deferred のどこへ伝播したかを明示する。design-only change は implementation 完了を意味しない。

**理由:** archive は履歴、design.md は現在の要求仕様、TODO.md は未実装 work の ledgerであり、どれか1つだけでは決定が実装済みか未実装かを判別できない。反映先を entry に書かないと、TODO 不要と判断したのか書き忘れたのかを区別できない。

**影響:** open question を解消する change では、implemented work、spec section、TODO entry、deferred judgment の該当するものを archive entry に書く。永続的な判断は decisions.md に残し、未実装の actionable work は TODO.md に残す。


## 2026-12-20: deferred observability scope

**決定:** nested zuru event forwarding と lazy load/init attribution は初期 contract に入れない。nested zuru subprocess では child JSONL を parent の command output text から二段階 decode する。lazy load/init では run-level `load.entry` / `load.package` を現行 contract の上限とする。

**理由:** nested forwarding がなくても child observability 情報は失われず、無修正 forwarding は `run_id` / span namespace / failure propagation を曖昧にする。lazy trigger attribution は upstream supportなしには安定しないが、現行の load scope 透明化では初期用途を満たし、実害が具体化していない。

**影響:** nested forwarding が必要になった場合は child event を無修正で混入せず、parent/child `run_id` と parent span を保持する additive envelope/correlation schema とする。lazy load/init の実害が具体化した場合は raw resolver metadata ではなく minigo upstream の logical lifecycle event hook を preferred shape とし、context propagation を trigger attribution の内部前提とする。

**証拠:** [deferred observability scope の決定](../sketch/ja/2026-12-20-deferred-observability-scope.md)

## 2026-12-20: file handle effect ownership

**決定:** returned file handle coverage の最終 implementation location は zuru facade ではなく minigo upstream の filesystem effect hook / file facade とする。zuru は hook の consumer に留め、complete object facade を duplicate しない。raw file descriptor / `SyscallConn` 経由の mutation は trusted execution 前提の complete capture 対象にしない。

**理由:** minigo は `*os.File` object facade の method surface、path spelling、`APIType` / `UnwrapHost` を既に所有している。zuru が package-level constructor を patch すると upstream facade を bypass し、`f.Name()` の script-visible semantics を変えることが観測された。file method coverage は object surface の owner が必要であり、filesystem boundary observability は zuru 固有ではなく minigo embedder 一般の benefit がある。

**影響:** zuru の selected package-level coverage は upstream hook 統合までの interim とする。constructor patch が upstream file facade の `Name` semantics を壊す問題は bug として扱い、upstream hook/facade 統合後に selected patch の削除可否を検証する。coverage limitation は docs/event に残す。

**証拠:** [file handle effect boundary の比較](../sketch/ja/2026-12-20-file-handle-effect-boundary.md)

## 2026-12-20: Taskfile test layout

**決定:** Taskfile 側テストは pure helper unit test と zuru behavior test に分ける。pure helper は `taskfile_test.go` / `task_helpers_test.go` に `//go:build task` を付けて `go test -tags task ./...` で実行し、`task.*` intrinsic は直接呼ばない。task execution、dependency composition、command output dependent branch は zuru record/replay でテストし、stable fixture は secret review のうえ `testdata/zuru/*.trace.jsonl` に置く。通常の Go test から zuru binary を起動する wrapper は初期推奨にしない。

**理由:** public `task` declarations は compile-time stub であり、compiled Go test から intrinsic を呼ぶと panic する。一方、pure helper まで replay fixture に寄せると feedback が遅い。wrapper test を標準にすると binary build、fixture 更新、secret artifact の責務が `go test` に隠れる。

**影響:** intrinsic を必要とする logic は pure helperに切り出す。Go unit test と zuru integration test の責務、実行時間、secret fixture の扱いを分ける。doctor/help/agent guide はこの分離を案内する。

**証拠:** [Taskfile test layout の比較](../sketch/ja/2026-12-20-taskfile-test-layout.md)

## 2026-12-20: command replay stdin streaming semantics

**決定:** rewind できない streaming stdin reader は record/replay mode では unsupported strict error とし、command を実行しない。digest 対象は reader の未読 suffix とし、buffered reader は位置を変えず、seekable reader は stream hash して元位置へ rewind する。stdin 値そのものは fixture に保存しない。通常実行の streaming stdin は制限しない。

**理由:** streaming reader を消費せず digest 化できなければ、replay key と実実行入力の両方を保証できない。implicit buffering は backpressure と memory cost を変え、stdin を key から外すと異なる入力へ fixture を誤配する。

**影響:** `bytes.Buffer` / `bytes.Reader` / `strings.Reader` と seekable reader は replayable input として扱う。non-rewindable streaming reader を使う command は通常実行できるが、record/replay では `kind:"replay"` で失敗し partial fixture を残さない。seekable input は全量 memory buffer せず、入力サイズに比例した read cost を1回受け入れる。

**証拠:** [command replay stdin streaming semantics の比較](../sketch/ja/2026-12-20-command-replay-stdin-streaming.md)

## 2026-12-20: os.Exit propagation semantics

**決定:** Taskfile 内の `os.Exit(code)` が要求した code は zuru process exit status に伝播しない。code 0 を含むすべての `os.Exit` を `kind:"exit"` failure に正規化し、要求 code は error object の `requested_exit_code` に保持する。`run.end.exit_code` は zuru process 自身の broad category に固定し、通常の失敗では 1 とする。

**理由:** script 要求 code は zuru の `usage` (2)、internal error (3)、cancellation (130) と衝突し得る。また `os.Exit` は正常 return ではなく interpreter process termination request であり、defer skip や sibling script goroutine termination を伴うため成功扱いにできない。

**影響:** dependency 経由では run-level kind `dependency` を優先しつつ、error chain が `os.Exit` に由来するなら `requested_exit_code` を保持する。graceful drain は `os.Exit` より前に host command へ入っていた subprocess lifecycle の観測に限られ、尚未開始 sibling task/command の開始は保証しない。composable な失敗には `os.Exit` ではなく error return を使う。

**証拠:** [os.Exit propagation semantics の比較](../sketch/ja/2026-12-20-os-exit-propagation.md)

## 2026-12-20: parallel dependency failure semantics

**決定:** `task.Deps` の初期 default は graceful drain とする。開始済み sibling dependency は failure 後も完了まで wait し、成功した sibling lifecycle を閉じる。複数 failure がある場合は completion race ではなく dependency argument 順の先頭 error を返す。fail-fast cancellation は初期 default にしない。

**理由:** dependency failure で run を早期終了すると、orphan subprocess と欠けた `cmd.end` / `task.end` を残し、agent が lifecycle invariant を検算できない。一方、interpreter goroutine を task-local error attribution を保って中断する upstream API がないため、fail-fast は安全な default にできない。

**影響:** sibling dependency が終わるまで run も終了しない。`os.Exit` は process termination request なので、この graceful drain の例外として別に扱う。fail-fast は opt-in policy として subprocess tree cancellation と interpreter interruption の design が揃ってから再検討する。

**証拠:** [parallel dependency failure semantics の比較](../sketch/ja/2026-12-20-dependency-failure-semantics.md)

## 2026-12-20: run.end task count fields

**決定:** `run.end` の task 関連 count は `task_started_count` / `task_info_count` に分け、曖昧な `task_count` は emit しない。`task_started_count` は emit された `task.start` lifecycle invocation 数、`task_info_count` は emit された `task.info` discovery event 数とする。

**理由:** invocation 数と discovery 数は別概念であり、単一 field を command ごとの意味にすると consumer が解釈を分ける必要がある。一方、常に invocation 数だけにすると `list` の primary output が終端 summary から読めない。

**影響:** event schema version は 3 とする。consumer は execution invariant を `task_started_count == count(task.start)` で検算し、discovery 数は `task_info_count` から読む。`run` では通常 `task_info_count` が 0、`list` では `task_started_count` が 0 になる。

**証拠:** [run.end task count semantics の比較](../sketch/ja/2026-12-20-run-end-task-count.md)

## 2026-12-20: design / decisions / open questions / archive の分離

**決定:** `design.md` は現在の要求仕様だけを書く文書とし、永続的な設計判断の理由は `decisions.md` に記録する。`open-questions.md` には未解決の論点だけを残し、解決済み entry は `open-questions-archive.md` に移す。

**理由:** `design.md` に要求仕様と行ったことの記録が混在すると、現在の要求なのか過去の観測なのかが読み手から分かりにくい。一方、resolved open questions を decisions へ転記すると同じ内容が二重に残る。

**影響:** 新しい設計判断をするときは、必要なら要求本文を `design.md`、未解決事項を `open-questions.md`、解決済み question を `open-questions-archive.md`、永続的な判断だけを `decisions.md` に分けて更新する。

## 2026-12-20: minigo observability upstream necessity の calibrated 分類

**決定:** minigo の observability gap を一律に upstream requirement とはみなさない。embedder-side の限界、zuru 側の重要度、minigo 側へ一般化できるメリットを分けて扱う。

- #1566 builtin `print`/`println`: `WithOutput` の documented contract と実装が衝突するので upstream blocker として追随する
- #1567 engine-controlled stderr: facade prototype が基本 surface で動き、実害は未確認なので現時点では blocker にしない。stdout/stderr の対称性は upstream メリットとして伝える
- #1568 output attribution: parallel ordinary output は embedder-side で sound に attribution できず、concurrent embedded execution の output correlation として upstream design question に値する
- #1569 load/init tracing: 現在の zuru contract は run-level load trace で足りるので defer を受け入れる。lazy trigger/init attribution は debugging 精度改善候補
- #1570 filesystem effects: trusted dry-run では returned handle coverage が重要だが、complete coverage は upstream scope が大きいので即時 blocker にせず design tradeoff として扱う

**理由:** zuru に便利なことと minigo upstream が持つべき requirement は同じではない。一方、zuru 側で workaround prototype が動くことと upstream API が不要なことも同じではない。

**影響:** active TODO は #1566、#1568、#1570 の upstream 判断追随に絞る。#1567/#1569 は実害が具体化した場合だけ再検討する。

**証拠:** [minigo observability issue triage の再確認](../sketch/ja/2026-12-20-minigo-observability-issue-triage.md)

## 2026-12-20: ordinary script output attribution

**決定:** caller-aware な ordinary script output は run-level ではなく、emitting task/span に attribution する。minigo `WithOutput` writer の optional interface `TaskOutputWriter` を使い、zuru は `runtime.Task` を dependency invocation map に対応付ける。これは 2026-12-19 の interim run-level contract を supersede する。

**理由:** parallel execution の byte stream から emitting task を embedder-side で復元できない一方、upstream が caller task を output writer に渡せば `fmt.Print*`、builtin `print` / `println`、direct stdio write を既存 schema から additive に attribution できる。zuru の task 概念を upstream type に直接入れず、correlation は zuru 側の mapping に留められる。

**影響:** script execution surface の output には `task` / `span_id` を付ける。host internal write や subprocess output のように caller context を失う byte stream は引き続き run-level とし、推測で attribution しない。`task.Log` は structured log message の contract として残る。

**証拠:** [minigo#1568](https://github.com/podhmo/minigo/issues/1568)、[`TestDependencyScriptOutputHasTaskAttribution`](../../cmd/zuru/main_test.go)

## 2026-12-19: output attribution の interim contract

**決定:** ordinary `fmt.Println` / direct stdio write は run-level `script.output` とし、`task` / `span_id` を推測で付けない。attribution が必要な structured log は `task.Log` を使う。

**理由:** minigo v0.1.0 の output writer には caller task context がない。parallel execution では byte stream から emitting task を復元できず、single task でも推測による attribution は contract を曖昧にする。

**影響:** `task.Log` は task attribution を保証する。ordinary output attribution は upstream design question として残し、現行 schema の例外にはしない。

**証拠:** [output interception surface の検証](../sketch/ja/2026-12-19-output-interception-surface.md)、[`TestDependencyScriptOutputHasNoTaskAttribution`](../../cmd/zuru/main_test.go)

## 2026-12-19: core output/model decisions

**決定:** zuru process の stdout は machine-readable JSONL とし、zuru 自身は process stderr を通常使わない。human-readable rendering は主出力に混ぜない。task model は mage-like な Go function とし、YAML DSL にはしない。Taskfile は trusted code で、sandbox を目的にしない。public API は `task` package に限定する。

**理由:** agent は色付き文字列ログではなく型付き event stream を consume できる必要がある。Taskfile は普通の Go source として書けることが中心要件であり、runner internals の自由な変更を残すため public surface を小さくする。

**影響:** dry-run も文字列ではなく structured event を出す。command fake は zuru の command execution layer に埋め込む。
