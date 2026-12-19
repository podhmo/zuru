# Taskfile の Go tooling UX の検証

created: 2026-12-19

## 目的

open question `taskfile-go-tooling` を検証し、`//go:build task`、module layout、editor/gopls、`go test`、import resolution の UX を確認する。Taskfile が普通の Go source として扱えない場合、file naming や package layout を再検討する。

確認したいことは次の4つである。

- `//go:build task` 付き Taskfile が通常の `go test` / `go build` から外れるか
- `-tags task` や named file 指定で Go tooling が使えるか
- zuru dependency や symbol collision がどこで見えるか
- gopls が build tag 付き Taskfile をどう扱うか

非目標:

- 各 editor の設定 UI 全体の検証
- zuru の `init` / `doctor` implementation
- task code 専用 test framework の設計
- dev container や editorconfig の配布

## 結論

`Taskfile.go` + `//go:build task` の layout は維持してよい。完全に zero-config ではないが、Go tooling の挙動は説明可能で、zuru の実行 model と矛盾しない。file naming や package layout を変えるほどの悪さではない。

観測上の UX は次である。

- 通常の `go test ./...` / `go build ./...` から Taskfile は外れる。application artifact に混入しない
- `go test -tags task ./...` では Taskfile も type-check され、`github.com/podhmo/zuru/task` の不足や symbol collision を検出できる
- `go test Taskfile.go` は named file mode で成功する。task file 単体の軽い確認に使える
- gopls v0.25.0 は default では build tag で除外された Taskfile を type-check しなかった。`GOFLAGS=-tags=task` 環境では Taskfile 内の type error を報告した
- module-less directory では Go tooling が成立しない。zuru execution は module-less を許すが、editor/type-check UX は module 前提である

重要な落とし穴は、通常の Go command が Taskfile を無視するため、dependency missing や collision も default では見えないことである。zuru は `doctor` / `init` で次を案内する必要がある。

1. editor support が必要なら Taskfile 側 module に `github.com/podhmo/zuru` を require する
2. Go tooling 全体で確認するときは `-tags task` または `GOFLAGS=-tags=task` を使う
3. root `Taskfile.go` は application package と namespace を共有するため、helper name collision は Taskfile 側で避ける
4. module-less execution は runtime fallback であり、editor support の前提ではない

## 方法

実験コード: `experiments/taskfile-tooling/`

再現条件:

- zuru branch: `devin/1797688838-open-questions-investigation`
- Go: `go1.27.1 linux/amd64`
- gopls: `v0.25.0`
- 実行日: 2026-12-19

gopls は experiment には vendored binary として含めていない。再現時は次を入れて `PATH` を通す。

```sh
go install golang.org/x/tools/gopls@v0.25.0
```

実行:

```sh
cd experiments/taskfile-tooling
go run .
```

fixture は root module、application `app.go`、`//go:build task` 付き `Taskfile.go`、local replace した zuru stub を持つ。zuru 本体の public `task` package は未実装なので、experiment 内に最小 stub module を作り、import resolution と type-check だけを見ている。

## 観測

harness は全 assertion を満たし exit code 0 だった。

| scenario | command / 状態 | 観測 | 意味 |
| --- | --- | --- | --- |
| build-tag lifecycle | `go test ./...` / `go build ./...` | 両方成功 | tagged Taskfile は通常 build/test に入らない |
| build-tag lifecycle | `go test -tags task ./...` | 成功 | zuru stub がある場合、tagged task file も type-check できる |
| build-tag lifecycle | `go list` | default: `GoFiles=[app.go]`, `IgnoredGoFiles=[Taskfile.go]`。`-tags task`: `GoFiles=[Taskfile.go app.go]` | build constraint が Go package loading に効いている |
| build-tag lifecycle | `go test Taskfile.go` | 成功 (`command-line-arguments`) | named file mode でも compile/test できる |
| missing zuru dependency | default `go test ./...` | 成功 | tagged Taskfile の missing import は default では見えない |
| missing zuru dependency | `go test -tags task ./...` | `no required module provides package github.com/podhmo/zuru/task` | editor/type-check support には module dependency が必要 |
| duplicate symbol | default `go test ./...` | 成功 | application と task helper の collision は default では見えない |
| duplicate symbol | `go test -tags task ./...` | `Duplicate redeclared in this block` | root Taskfile は application package と namespace を共有する |
| module-less directory | `go test ./...` / `go list` | module 不在で失敗 | module-less execution はできても Go tooling UX はない |
| gopls v0.25.0 | default `gopls check Taskfile.go` | Taskfile 内に入れた `undefinedSymbol` error が出ない | default では excluded file を type-check しない |
| gopls v0.25.0 | `GOFLAGS=-tags=task gopls check Taskfile.go` | `undefined: undefinedSymbol` を報告 | build tag を tooling に渡せば diagnostics は動く |

`gopls symbols` は default でも syntax level の symbol を返したが、これは type-check diagnostics とは別なので、editor UX の根拠には使わない。

## 解釈

### layout は維持するが tooling contract を明示する

`//go:build task` は application artifact への混入を防ぐために有効である。zuru の explicit file set は build tag で除外された file でも load できるため、runner semantics と矛盾しない。

一方、同じ tag は Go tooling からも隠す。これは bug ではなく build constraint の当然の結果である。したがって zuru は「普通の Go source だから常に editor に見える」とは言えない。正しい contract は次である。

- runtime execution: module-less でも動く。host binding が zuru/task を shadow する
- editor/type-check: module と zuru dependency が必要。build tag も考慮する
- whole-package check: `-tags task` を使う
- single-file smoke check: `go test Taskfile.go` や zuru 側の `list` / `doctor` を使う

### root layout の collision は許容する

root `Taskfile.go` は application と同じ package namespace に入る。`-tags task` で初めて collision が見える。これは不便ではあるが、task file を dedicated directory に移すと cwd anchor、path の直感性、file loading scope が複雑になる。collision は `Task` prefix などの命名で回避できるため、layout 変更の理由にはしない。

### gopls は explicit configuration が必要

gopls v0.25.0 では、default では build constraint で除外された Taskfile の type error を報告しなかった。`GOFLAGS=-tags=task` では報告した。editor 側では通常 `gopls` の `build.buildFlags` に `-tags=task` を入れることになるが、repository 全体に適用すると application+task の合一 namespace も type-check されるため collision が見える。これは正しいが noisy にもなり得る。

したがって zuru は editor settings を強制せず、`doctor` で現在の module/dependency/tag 状態を説明する方向にする。

### rejected alternatives

- **build tag を付けない**: application build/test に Taskfile と zuru dependency が混入する。
- **task 専用 directory を必須にする**: collision は減るが、cwd/path anchor と project root task の UX が悪くなる。
- **module-less execution をやめる**: minigo/zuru の runtime 上は必要ないが、editor support と runtime execution を混同することになる。両者を分ける。
- **gopls が常に見える前提で設計する**: build tag 付き file は default では type-check されない。doctor/init で導線を補う。

## 残っていること

- `zuru doctor` / `zuru init` で module、zuru dependency、build tag、named-file smoke check の状態を案内する。`TODO.md` に追加する。
- Taskfile 内で test helper を書く場合の推奨 layout は未確定である。`-tags task` を使う repo-local test と、zuru の replay test をどう分けるかは open question `taskfile-test-layout` に残す。
- editor ごとの設定例は必要になった時点で docs に書く。design には `-tags task` / `GOFLAGS=-tags=task` の contract だけを残す。
