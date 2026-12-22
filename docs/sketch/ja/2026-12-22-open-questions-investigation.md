# open questions investigation snapshot

created: 2026-12-22

## 目的

`docs/ja/open-questions.md` の未決事項を、TODO消化で得た evidence と現行コードの調査で整理する。ここでは各問いについて、今決められるか、推奨案は何か、決定に欠けている入力は何かを示す。

非目標:

- open question をこの report だけで全て close すること
- failure selection や release linking の implementation をここで行うこと
- E1 agent adapter を実装せずに MCP 効果を断定すること

## 結論

| question | 状態 | 推奨案 |
| --- | --- | --- |
| `bare-binary-release-linking` | decision-ready | Linux release artifact は `CGO_ENABLED=0` static build を canonical にする |
| `runtime-go-toolchain-contract` | 一部入力不足 | v0.1.0 では readable GOROOT requirement を残し、embedded stdlib は E1 need と resolver integration cost が実証されるまで採用しない |
| `dependency-graph-product-surface` | decision-ready | canonical は observed execution graph event/run record に留め、graph creation mode は採用しない。可視化は external projection から始める |
| `static-subdirectory-task-delegation` | decision-ready | static import を delegation contract にせず、recursive zuru subprocess を canonical delegation boundary に残す |
| `zuru-mcp-adoption` | blocked | E1 agent adapter と token/成功率測定がないため採否を決めない |
| `failure-context-selection` | decision-ready | `show --failed` は failed leaf subtree + ancestor identity-only を default にし、成功 sibling subtree を除く。full subtree は opt-in にする |

## 1. bare-binary-release-linking

### 観測

bare binary exploration run2 では、host default build が dynamic glibc binary で Alpine では loader 起因で起動せず、`CGO_ENABLED=0` build は static で Alpine でも起動した。size は dynamic 19,760,607 bytes、static 19,578,337 bytesで、static化に size cost はなかった。PR #99 の CI check は default artifact の link mode を観測しつつ、static candidate が static であることと Go-less Alpine で host-bound task を実行できることを検証する。

zuru 自身は cgo を必要としない。subprocess task は別 process なので、zuru binary を static にしても subprocess 側の libc resolution には影響しない。in-process host-bound `net` を script が使う場合、static build は Go pure resolver になり、NSS plugin や platform-specific resolution の細部は dynamic glibc buildと変わり得る。ただし zuru の中心 use case は build/test/release choreograph であり、この差より musl環境で起動しない配布事故の方が重大である。

### 推奨

Linux release artifact は `CGO_ENABLED=0` static build を canonical にする。開発用の local `go build` は dynamic のままでよいが、release task/matrix は static を明示し、CI は static artifact を smoke test する。macOS/Windows artifact は別 target なので、この決定を Linux libc policy として限定する。glibc/NSS 互換が必要な特殊配布があれば、static canonical とは別の unsupported/dynamic variant として扱う。

### 実装へ進む場合の作業

- `Taskfile.go` の `Release` に `CGO_ENABLED=0` を明示する
- multi-platform release matrix を作る場合も Linux artifact では同じ env を固定する
- Alpine smoke test を release artifact 名に合わせる

## 2. runtime-go-toolchain-contract

### 観測

current contract は partial bare-binary runtime に固定済みである。host-bound task は Go toolchainなしで動き、source-only stdlib import は readable GOROOT を必要とする。doctor はこの境界を説明する。

E2 では、現行 corpus が実際に使う source-only closure が `io/fs` + `internal/oserror` の31,090 bytesで、embedded payload cost は約47 KBだった。`log` を足しても約59 KBだが、`database/sql` で約358 KB、`net/http` で約5.9 MBに増える。したがって data cost だけなら狭小 curated bundle は安い。

resolver integration cost は data costより大きい。minigo `resolve.Resolver` API は package を filesystem directory/file list として返し、`GoScanResolver` / locator / loader は `os.ReadDir` / `os.ReadFile` / `go/build.MatchFile` を通じて real path を前提にしている。embedded FS を直接渡す抽象はない。実装選択肢は次の2系統である。

1. embedded payload を起動時または cache に materialize し、`resolve.WithGOROOT` で見せる
2. resolver/loader を virtual filesystem abstraction へ refactor する

1は upstream 変更を小さくできるが、writable temp/cache、multi-process coherence、cleanup、path identity、module/vendor resolution、host-bound package source twin を正しく扱う必要がある。2は cleaner だが minigo core の広い refactor になる。さらに zuru は `minigo.NewEngine` 後に `WithResolver` で tracer を差し替えているが、Engine constructor 自体が default resolver を作るため、Go-less runtime で constructor-time probing と embedded resolver注入の順序も upstream/embedding contract として整理が必要である。

### 推奨

v0.1.0 では readable GOROOT requirement を残し、embedded stdlib を公式 contract にしない。理由は、payload cost が低いのは現行 corpus限定で、general stdlib coverage の package policyが未決なこと、resolver integration costが data costより高いこと、E1で agent が Go-less source-only importを必要とする evidence がまだないことによる。

ただし「Go非依存化を永久に捨てる」意味ではない。E1で agent が bare environmentで source-only stdlibを必要とする頻度が高い、または `io/fs`/`log` 級の狭小 bundleで大半をカバーできると分かった場合は、materialize-to-cache prototype を upstream ではなく zuru側 spike として測り、正しく動くpackage policyを決める。`net/http`級まで求めるなら数MBの配布 costを明示的に受け入れる必要がある。

## 3. dependency-graph-product-surface

### 観測

d2 experiment では、dry-run/recorded event stream から nested dependency graph を復元し、external converter が SVG を作れた。nested zuru subprocess も argv heuristic と二段階 JSONL decodeで graph に含められた。一方、これは observed execution graph であり、conditional dependency、未実行 branch、failureで始まらなかった dependency、recursive subprocess の internal graph は完全には表れない。

graph-mode readiness では、現行 examples の dependency declaration はすべて先頭の unconditional declarationだったが、これは examples が依存APIを教えるために書かれているため一般化できない。unwind prototype は first declarationの `task.F` actual argsを取れる一方、2回目以降の declaration、effect後の declaration、nested execution edgeを落とした。first declaration前の runtime evaluationも実行された。したがって graph creation modeは制約付きでなければ partial graphを silent に生成する。

### 選択肢の評価

| choice | 利点 | 問題 |
| --- | --- | --- |
| external JSONL-to-d2 converter | core schemaを増やさない。observed graphという制約と自然に一致 | discovery/installationが弱い。recursive zuruはheuristic |
| `zuru graph` command | discoverable。stored run/live runへの統一入口にできる | inputが live execution か stored run かを決める必要がある。output formatと失敗時 semanticsが増える |
| graph artifact event | machine consumerがevent stream内で完結する | `dep.edge`/`task.start` が既に持つ情報を duplicate しやすい。observed graph制約は残る |
| graph creation mode | 実行せず構造を得られる可能性 | repeated/late/nested declarationを落とす。conditional/input-dependent graphをcompleteと誤認させる |

### 推奨

canonical product surface は引き続き observed execution graph event/run record とし、graph creation modeは採用しない。可視化は external projection から始める。`zuru graph` を将来入れる場合も「Taskfileを実行せず complete static graphを作る command」ではなく、stored runまたはinstrumented executionの projectionとして設計する。recursive subprocessは argv heuristicを schema contractにせず、delegation metadataを入れる場合は static-subdirectory-task-delegationの決定と一緒に扱う。

複数回 `Deps` を diagnosticsにする規約自体は graph modeを採用しなくても有用だが、現行 contractが runtime compositionを許している以上、それだけを理由に既存Taskfileを invalid にしない。

## 4. static-subdirectory-task-delegation

### 観測

static import experimentでは、non-main worker packageと build tagを調整すれば type-checkと zuru spike executionは可能だった。しかし `go doc`、CIの `./...`、gopls、zuru resolverの build tag surface に条件があり、そのままではタグ付き packageの解決に失敗する。

in-process boundary experimentでは、non-main package自体は direct executionできる一方、virtual cwdはtask単位で隔離されない。`os.Chdir`は同じsessionの後続 invocationに残り、parallel siblingが同名relative pathを混線させる。`NewSession`をfork前に分ければ隔離できるが、それは同一sessionの dependency dedup/package stateを共有する現在の zuru execution modelとは別の構成である。

### 推奨

static importを subdirectory task delegationの正式 contractにせず、recursive zuru subprocessを canonical delegation boundaryに残す。static importは同じprocess/module内の typed compositionや reusable task logicとしては有用だが、cwd isolation、process isolation、package init timing、unexecuted function import materializationが recursive subprocessと同じ意味を持たない。

static import routeを将来正式化する場合の最低条件は次の通り。

- minigoがtask単位またはsession分離されたvirtual cwdを提供し、parallel sibling isolationを保てる
- zuru resolverが `task` build tag surfaceを public contractとして扱える
- task identityが package修飾され、root/workerの同名taskが衝突しない
- 実行しない関数内 import の materialization errorを task localに閉じ込められる
- direct execution、graph metadata、rename追従、validationの責務が定義される

これらがない限り、subdirectory taskは `task.Run`/`task.RunIn` による recursive zuru subprocessで呼ぶ。nested graph consumerはその boundaryを subprocess nodeとして扱う。

## 5. zuru-mcp-adoption

### 観測

`--task-json`、`task.info.data.params_schema`、event schema single sourceが揃ったため、taskをMCP tool、doc commentをdescription、引数をschemaへ写す表面は薄く作れる可能性がある。ただし実装上の未決点は token効率だけではない。

- MCP clientにfull JSONLをそのまま返すと、run store導入前後と同じ出力量問題を抱える
- 長時間runをblocking tool callにするか、run idを返してpolling/query toolに分けるか
- failure時に digest、failed leaf context、full recordのどれを返すか
- side effectのあるtaskをagentが勝手に呼ばないよう、tool descriptionやconfirmation policyをどうするか
- working directory/Taskfile selectionをserver起動時に固定するか、tool引数にするか

E1 evaluation setとmeasurement protocolはできたが、agent adapterがなく、stdout-only / run-store / MCP conditionの成功率・total token・attemptsを測れていない。したがって採否判断に必要な主要 evidence がない。

### 推奨

現時点では採否を決めない。次の actionable input は E1 agent adapterである。adapterは特定 vendorに依存せず、case promptをagentへ渡し、workspace編集後にoracleを実行し、provider reported token usageとcontext注入bytesを metrics schemaで出す必要がある。MCP prototypeを作る場合も、まず read-only discovery (`list`, `show`, `help events`) と実行 (`run`) を分け、runはfull recordではなく digest/failure contextを返す設計にしないとtoken効率を測れない。

## 6. failure-context-selection

### 観測

E3では、現行「failed span + descendants」selectionは simple command failureでfull recordの約40%まで削減するが、parallel dependency failureでは約90%にしかならなかった。失敗したcaller taskの subtreeに成功 sibling outputが入るためである。

candidate「failed leaf subtree + ancestor identity-only」は noisy parallel failureで31,324 bytesから11,848 bytesへ減り、cause stderrを保ち成功 sibling outputを除外できた。single failureや成功 siblingがない caseでは現行と同じだった。多数の independent failureでは96,538 bytes vs 109,568 bytesと削減が限定的で、残るstderr本体が dominant だった。

### 推奨

`show --failed` のdefaultを failed leaf subtree + ancestor identity-only に変える。ancestor chainは task identity/lifecycleだけを残し、成功 sibling subtreeへは降りない。並行副作用やraceの診断には成功 sibling outputが必要な場合があるため、現行の全failed span descendants相当は `--failed-context=full` のようなopt-inとして残す。これは情報を消すのではなく、agentが最初に読む因果contextと、必要時に広げるcontextを分ける設計である。

implementation時の注意:

- independent multiple failureでは全failed leafを残す
- cancellation-only spanは causal failureにしない
- command failure leafではleaf subtreeのstdout/stderrを落とさない
- failure digestはあくまでsummaryであり、詳細はleaf queryかfull contextで辿る

## 残っていること

- E1 agent adapter implementationを TODO に追加する
- decision-readyな4件は、maintainerが推奨案を採用するか決めた後に open question entryを close し、implementation TODOへ分ける
- MCP adoption は E1 measurement後に再評価する
