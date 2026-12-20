# file handle effect boundary の比較

created: 2026-12-20

## 目的

open question `file-handle-effect-coverage` を検証し、`os.OpenFile` / `os.Create` が返す file handle 経由の mutation coverage を zuru facade、minigo upstream hook、complete object facade のどこに実装するかを決める。

非目標:

- upstream hook API の precise signature 実装
- raw file descriptor / `SyscallConn` 経由 mutation の完全 capture
- trusted Taskfile に対する security sandbox

## 結論

実装場所は **minigo upstream の filesystem effect hook / file facade** とする。zuru はその hook の consumer になり、zuru 内で complete object facade を duplicate しない。

理由は次である。

- minigo は既に `*os.File` object facade (`scriptFile`) を所有しており、path spelling、method surface、`APIType` / `UnwrapHost` を upstream で保守している
- zuru が package-level constructor を patch すると、その facade を bypass し、object semantics を劣化させることが今回観測できた
- file method coverage は package function replacement では実現できず、object method surface の owner が必要である
- effect observability/dry-run は zuru 固有ではなく、minigo embedder 一般の host-boundary observability として価値がある

したがって upstream issue [minigo#1570](https://github.com/podhmo/minigo/issues/1570) を採用方向とする。zuru 側の selected package-level coverage は upstream hook 統合までの interim に留める。raw fd や `SyscallConn` のような escape hatch は complete coverage の対象にせず、coverage limitation として明示する。

## 方法

実験コード: `experiments/file-handle-effect-boundary/`

再現条件:

- base branch: `devin/1797747900-taskfile-test-layout`
- Go: `go1.27.1 linux/amd64`
- minigo: `v0.1.1-0.20261220011509-43c6e11afebc`
- 実行日: 2026-12-20

実行:

```sh
cd experiments/file-handle-effect-boundary
go run .
```

harness は2つの実行を比較する。

1. zuru patch を通さない minigo baseline で `os.OpenFile("x.txt", ...) -> f.Name()` を観測する
2. zuru の patched `os.OpenFile` 経由で同じ script を実行し、`f.Name()`、`effect.start`、returned handle `WriteString` の実 mutation を観測する

## 観測

| 観測点 | minigo baseline | zuru patched constructor |
| --- | --- | --- |
| `f.Name()` | `x.txt` | `/tmp/.../zuru-fixture/x.txt` |
| constructor effect | なし | `effect.start` `op=openfile` |
| `WriteString` effect | なし | なし |
| real file content | `hello` | `hello` |

重要なのは `f.Name()` の差である。minigo upstream の `scriptFile` facade は script が指定した relative spelling `x.txt` を保持する。一方、zuru の patch は resolved absolute pathで `os.OpenFile` を呼び、raw `*os.File` を返すため、`Name()` が absolute path に変わる。これは単なる observability gap ではなく、zuru patch が upstream object facade を bypass して script-visible semantics を変えている証拠である。

## 解釈

### zuru facade は duplication cost が高い

zuru 内で returned file wrapper を作れば `WriteString` / `WriteAt` / `Sync` を intercept できる。しかし `*os.File` の method surface は広く、read、seek、deadline、readdir、type identity、host API への unwrap、error path spelling を含む。minigo は既にこの facade を internal `scriptFile` として実装している。zuru が別実装を持つと、method surface の差が interpreter compatibility bug になる。

### upstream hook は zuru 専用ではない

filesystem effect の observability/suppression は dry-run runner だけでなく、minigo embedder 一般の host boundary 制御である。upstream は host stdlib implementation、source-interpreted package、object facade のどこを mutation が通るかを知っている。したがって zuru need から始まったとしても、minigo 側に置く general use case がある。

### complete object facade を目標にしない

`SyscallConn` や raw fd を host API に渡す経路まで完全に追うには、object facade だけでは足りない。zuru は trusted Taskfile を前提にしており、security sandbox を作らない。したがって目的は complete prevention ではなく、主要な Go-level mutation の observability/dry-run 精度向上である。coverage limitation は docs/event に残す。

### main prototype との比較

main の先行 prototype は `Create` / `OpenFile` / `CreateTemp` など constructor event を package-level patch に追加し、dry-run では returned-handle API を strict unsupported にしていた。これは初期の conservative fallback として妥当だが、今回の比較で constructor patch が upstream `scriptFile` の `Name()` semantics を壊すことが分かった。したがって package-level patch をさらに広げる方向ではなく、upstream hook/facade へ寄せる。prototype 側の constructor event coverage は interim として残しつつ、facade semantics regression は bug として TODO に積む。

### rejected alternatives

- **zuru 内 complete object facade**: upstream `scriptFile` と重複し、method surface/type identity/unwrap semantics の保守費が高い。
- **package-level patch のまま coverage 完了とみなす**: returned handle method write を見逃し、constructor の script-visible semantics も変わる。
- **coverage を諦めて docs だけにする**: trusted dry-run の主要目的には反する。interim limitation としてはよいが最終形ではない。
- **raw fd まで complete capture を必須にする**: upstream 責務と実装 cost が大きく、trusted execution の zuru requirement を超える。

## 残っていること

- upstream hook / facade implementation は [minigo#1570](https://github.com/podhmo/minigo/issues/1570) で進める。
- zuru の constructor patch が `f.Name()` の relative spelling を壊す問題は bug として `TODO.md` に記録する。
- upstream hook 統合後、zuru の selected package-level patch をどこまで削除できるかを検証する。
