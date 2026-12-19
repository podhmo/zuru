# subdirectory task の呼び方

created: 2026-12-19

## 目的

subdirectory に置いた task をどう呼ぶべきかを、minigo v0.1.0 で実際にできることと併せて整理する。

確認したいことは次の3つである。

- same-module 内の subpackage import が使えるか
- subdirectory の named file / file list / directory ref がどこまで実行できるか
- nested module があるとき root engine と separate engine で何が変わるか

非目標:

- zuru の namespace API の final syntax
- dependency graph を跨いだ dedup 仕様
- recursive zuru subprocess の JSONL forwarding implementation

## 結論

初期版は次のように分けるのがよさそうである。

1. same-module の reusable logic は普通の Go import を使う
2. independent な subdirectory task set は `zuru run -f subdir/Taskfile.go` で直接実行する
3. root task からの delegation は、最初は recursive zuru subprocess で扱う
4. in-process namespace API は有望だが、dependency dedup、engine lifecycle、event attribution を設計してから追加する

minigo は same-module subpackage import と same-module subdirectory named file executionを問題なく実行できた。一方、cross-directory file list は拒否され、nested module の directory ref も root engine では拒否された。nested module を跨ぐ場合は engine を subdirectory 側に作り直す必要がある。

## 方法

実験コード: `experiments/subdirectory-tasks/`

再現条件:

- zuru branch: `devin/1797677990-initial-design`
- minigo: `v0.1.0`
- Go: `go1.27.1 linux/amd64`
- 実行日: 2026-12-19

実行:

```sh
cd experiments/subdirectory-tasks
go run .
```

fixture は root module `fixture.test/root`、same-module subpackage `subtasks`、same-module subdirectory `subdir`、nested module `fixture.test/nested` を持つ。

## 観測

| scenario | result | 意味 |
| --- | --- | --- |
| same-module-import | success (`root:sub-build`) | root Taskfile から subpackage を import できる |
| same-module-subdir-runfile | success (`subdir-task`) | same-module subdirectory の named file を実行できる |
| cross-directory-file-list | failure | `RunFiles` は異なる directory の file list を拒否する |
| nested-module-from-root-engine | success (`nested-task`) | import を持たない named file は root engine でも実行できる |
| nested-module-import-from-root-engine | failure | import resolution は root module context に固定される |
| nested-module-import-separate-engine | success (`nested-import:ok`) | nested module 側で engine を作れば import できる |
| nested-module-dir-ref-from-root-engine | failure | nested module の directory ref は explicit に拒否される |
| nested-module-separate-engine | success (`nested-task`) | nested module 側 engine で named file を実行できる |
| same-module-package-ref | success | import path package ref から function call できる |

representative error:

```text
named files must all be in one directory
```

```text
directory ref "$ROOT/nested" belongs to module "fixture.test/nested" ...
directory refs do not retarget the module context
```

harness は全 assertion を満たし exit code 0 だった。

## 解釈

### minigo でできること

minigo v0.1.0 では、少なくとも次ができる。

- same-module subpackage の source import
- import path package ref からの function call
- same-module subdirectory にある named `.go` file の実行
- nested module 側に anchor した別 engine での実行

一方で、cross-directory file list は Go の file-list execution と同じく拒否される。また、nested module directory ref は module context を retarget しない仕様なので拒否される。

注意点として、nested module 内の named file でも import を持たなければ root engine で実行できた。しかしこれは nested module context ではなく root module context で実行しているため、import resolution が root module に固定される。zuru がこれを nested module task の実行として扱うと、簡単な case だけ動いて dependency 解決では壊れる。従って zuru は nested module を検出したら root engine を使い回さず、directory ごとの engine context を切り替えるべきである。

### 呼び方の候補

| 方式 | 良い点 | 悪い点 | 判断 |
| --- | --- | --- | --- |
| same-module subpackage import | Go native。型と editor support が使える | module が必要。task ではなく reusable logic の呼び出し。cwd は移らない | reusable logic には推奨 |
| `zuru run -f subdir/Taskfile.go` | explicit。module/cwd boundary が分かりやすい | root task からの composition ではない | 初期 CLI で必須 |
| recursive zuru subprocess | engine/module/cwd を完全に分けられる。nested module に強い | process 分離により dedup や span 相関が弱い。nested JSONL をどう扱うか必要 | 初期 delegation として採用候補 |
| in-process namespace API | zuru event stream、cancellation、dedup と統合できる | engine lifecycle、module boundary、task identity、error attribution の設計が必要 | 有望だが後続設計 |
| cross-directory explicit file set | なし | minigo/Go の file-list rule に反する | 採用しない |

### recursive subprocess と JSONL

recursive zuru subprocess は実装上最も単純だが、parent から見ると child zuru の JSONL event は単なる command output text に見える。agent が二段階で decode すれば情報は失われない一方、parent の span tree には直接繋がらない。初期はこれを許容し、in-process namespace API で解決するか、child event forwarding protocol を別途設計する。

### rejected alternatives

- **cross-directory file list で一つの package にする**: minigo が拒否し、Go の file-list semantics にも反する。
- **nested module を root engine で実行する**: import が無い case だけ動くため、partial success になる。nested module では engine を作り直す。
- **subdirectory sibling を自動 scan する**: file loading scope の実験と同じく、implicit scope は unintended source inclusion を招く。

## 残っていること

- 初期実装では `zuru run -f subdir/Taskfile.go` が正しい cwd/module context を持つことを確認する。
- root task から subdirectory task を呼ぶ初期方式として recursive zuru subprocess を document するかどうか決める。
- in-process namespace API は dependency dedup、event span、cancellation、module boundary の design issue として残す。
- 上記の未決部分は `docs/ja/open-questions.md` に切り分ける。
