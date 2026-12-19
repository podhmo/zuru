# file effect coverage policy の検証

created: 2026-12-19

## 目的

open question `file-effect-coverage-policy` を検証し、filesystem effect の coverage を zuru のどこまでの責務にするか決める。特に次を見る。

- `os` の mutation API を minigo v0.1.0 の `BoundSymbols` から enumerate できるか
- package symbol replacement が source-interpreted package 経由の mutation に効くか
- patch していない API や returned file handle 経由の mutation を見逃すか
- 全量保証のために minigo upstream hook / facade layer を先に作る必要があるか

非目標:

- full `os.File` facade implementation
- dry-run fake filesystem semantics の final design
- symlink/race safe sandbox の設計
- subprocess 内部で発生する filesystem mutation の追跡

## 結論

初期 zuru は high-value mutator の explicit coverage に留める。全量保証のための minigo upstream hook / complete facade layer は foundation の blocker にしない。

対象は package-level API のうち、少なくとも次を優先する。

- filesystem mutator: `Chmod`, `Create`, `CreateTemp`, `Link`, `Mkdir`, `MkdirAll`, `MkdirTemp`, `OpenFile`, `Remove`, `RemoveAll`, `Rename`, `Symlink`, `Truncate`, `WriteFile`
- environment/process-state mutator: `Chdir`, `Clearenv`, `Setenv`, `Unsetenv`

重要な制限は次である。

- patch した package-level API 自体は観測できるが、`OpenFile` / `Create` が返す file handle に対する method call (`WriteString`, `WriteAt`, `Sync` など) は別 surface であり、package-level patch だけでは追えない
- patch していない package-level API は観測できない
- host-internal code や subprocess 内部の mutation は zuru の in-process coverage では追えない
- `os` bound symbols は minigo version / Go version で増減し得るため、coverage list は hard-code せず enumerable metadata と docs に出す

したがって初期の dry-run/trace contract は「zuru が coverage list に入れた interpreted source API call を説明する」であり、「全 filesystem mutation を保証する」ではない。全量保証が必要になった場合は、file handle facade、package-level mutator registry、central hook のどこを upstream に持つかを別途設計する。

## 方法

実験コード: `experiments/file-effect-coverage/`

再現条件:

- zuru branch: `devin/1797688838-open-questions-investigation`
- Go: `go1.27.1 linux/amd64`
- minigo: `v0.1.0`
- 実行日: 2026-12-19

実行:

```sh
cd experiments/file-effect-coverage
go run .
```

fixture は user module `fixture.test/effects` を持つ。entry `Taskfile.go` は直接 `os` を import せず、source-interpreted な `helper` package 経由で次を呼ぶ。

- `helper.WriteSelected`: `os.WriteFile("write.txt", ...)`
- `helper.WriteUnpatched`: `os.OpenFile("openfile.txt", ...)` で開き、returned file handle の `WriteString` で書く

host 側では `os.WriteFile` だけを package symbol replacement で patch し、event を記録しつつ実 mutation も行う。`os.OpenFile` は patch しない。patch が source package 内の import 経由でも効くか、patch していない API が event に出ないかを assertion した。

## 観測

harness は全 assertion を満たし exit code 0 だった。

| check | 観測 | 意味 |
| --- | --- | --- |
| `os` symbol enumeration | `BoundSymbols("os")` は 92 symbols。高価値 filesystem mutator 14個と environment/process-state mutator 4個を enumerate できた | coverage list は手作業列举だけでなく runtime metadata と照合できる |
| patched `os.WriteFile` | source-interpreted helper 経由で `writefile:start write.txt` / `writefile:ok write.txt` が出た | package symbol replacement は source package 内の `os` import 利用にも効く |
| real mutation | `write.txt` が作成された | observation patch は effect 実行と両立する |
| unpatched `os.OpenFile` | `openfile.txt` は作成されたが event は出なかった | selective coverage では unpatched mutation を必ず見逃す |
| returned handle method | `OpenFile` が返した file の `WriteString` に対応する event はなかった | package-level API coverage だけでは file handle 経由の mutation を追えない |

## 解釈

### selective coverage は実用価値がある

多くの task script は `WriteFile`、`MkdirAll`、`RemoveAll`、`Rename`、`os/exec` などの package-level helper を直接使う。これらを patch すれば、主要な effect plan と dry-run skipped event を説明できる。experiment では source-interpreted helper package 内からも patched symbol が呼ばれたため、「Taskfile 本体だけでしか効かない」問題はない。

### complete coverage は初期費用に見合わない

complete coverage には次の全部が必要になる。

- package-level mutator registry
- `os.File` facade / wrapper と method interception
- path-like object、file descriptor、hard link、symlink、rename の normalized representation
- host-internal implementation と subprocess indirect effect の境界説明
- dry-run 時に returned handle を安全に見せる fake object semantics

これは agent-first runner の foundation より大きい。最初から全量保証を目標にすると、dry-run/trace の core 実装が止まる。したがって upstream hook も今は作らない。

### package-level coverageでも semantics は event schema で明示する

`OpenFile` を patchすれば open/create 自体は event 化できる。しかし returned handle への write は追えないので、「file mutation を完全に trace した」とは言えない。event/data/docs には `coverage: selected-os-package-mutators` のような coverage marker を入れ、利用者が全量保証と誤認しないようにする。

dry-run では package-level mutator を skipped effect として event に出せる。ただし `Create` / `OpenFile` が返す handleを後続処理が使う場合、実ファイルを作らずに型互換な handle を返すのは難しい。初期実装はこの shape を unsupported / conservative fallback として扱い、全 API を同じ dry-run semantics に押し込まない。

### rejected alternatives

- **minigo upstream central hook を先に作る**: hook API と effect taxonomy の設計が先に必要になり、zuru foundation が止まる。
- **complete `os` facade を zuru に最初から作る**: file handle、fd、platform-specific behavior、error identity の compatibility が重い。
- **coverage list を固定の hidden implementation detail にする**: minigo/Go の symbol surface が変わった時に silent gap になる。enumerable metadata と docs に出す。
- **unobserved mutation を silent success とみなす**: coverage 外であることを schema/docs に明示する。

## 残っていること

- `os.File` returned handle 経由の write/truncate/sync、file descriptor 経由の mutation、host-internal source package の mutation coverage は unresolved である。必要になった場合は upstream/facade design の open question を新たに立てる。
- dry-run で `Create` / `OpenFile` のような returned-handle API をどう扱うかは implementation task 側で conservative fallback を決める必要がある。
- `effect boundary` / `dry-run` TODO に selected coverage と coverage marker の方針を反映する。
