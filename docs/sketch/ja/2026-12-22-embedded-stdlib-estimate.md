# embedded stdlib 見積もり

## 目的

E2 として、zuru が実際に使っている source-only stdlib package の集合を測り、その source を embedded data として持たせた場合の zuru binary size を見積もる。runtime の Go toolchain dependency をなくす roadmap の費用感を決める材料にする。

非目標:

- embedded stdlib resolver を実装すること
- Go toolchain 非依存化の可否をこの report だけで決めること
- 任意の利用者 Taskfile が import し得る全 stdlib の網羅的な対応表を作ること

## 結論

現在の examples、root Taskfile、contract test fixture、representative run が実際に使う source-only stdlib package は `io/fs` だけだった。closure は `io/fs` と `internal/oserror` の2 package・10 file・31,090 bytes で、この集合を zuru binary に embedded data として入れた場合の増分は約47 KB だった。

ただし、この小ささは現行 corpus が host-bound package (`fmt`, `os`, `os/exec`, `strings`, `time` など) に強く偏っている結果である。一般の Taskfile は source-only package を自由に import できる。感度分析では `log` 追加でも約59 KB、`database/sql` 追加で約358 KB、`net/http` 追加では約5.9 MB の増分になった。`net/http` は GOROOT vendor の `golang.org/x` dependency を含めると source-only dependency closure が122 package・495 file・5,865,530 bytes に広がるためである。

したがって E2 の示唆は「embedded stdlib は一律に高すぎる」ではなく、**curated な狭小 bundle は安いが、一般的な Go stdlib 互換を目指すと package 選択が binary size を大きく左右する**である。現行 corpus だけを保証するなら埋め込み費用は小さい。一方、general purpose task runner として任意の `net/http` 系 Taskfile を Go toolchain なしで動かすには数 MB 級の cost を受け入れるか、対応 package を制限する必要がある。runtime contract の決定は引き続き open question に残す。

## 方法

実験コード: `experiments/embedded-stdlib-estimate/`

再現条件:

- Go: `go1.27.1 linux/amd64`
- minigo: `v0.1.1-0.20261221170302-e79747287de2`
- zuru: このブランチから build した binary
- 実行日: 2026-12-22

実行:

```sh
go build -o /tmp/zuru-current ./cmd/zuru
(cd experiments/embedded-stdlib-estimate && go run . ../.. /tmp/zuru-current)
```

corpus は次の3系統である。

1. `examples/` の build tag `task` を持つ Go source と root `Taskfile.go`
2. `cmd/zuru/*_test.go` に埋め込まれた parse 可能な Go source fixture
3. `examples/01-taskfile-basics` の representative run が emit した `load.package` event のうち `standard:true` の package

direct import が host-bound かどうかは `Engine.BoundOf` で判定し、host-bound でない stdlib import を source-only seed にした。runtime load event に現れた package は host binding の source twin として実際に source load されているので、bound 判定に関係なく seed に含めた。seed から build-selected source file の import を辿り、host-bound package を除く stdlib source closure を作った。`golang.org/x/...` import は外部 module として扱わず、GOROOT `src/vendor` にある stdlib vendored dependency も対象に含めた。

binary size は synthetic projection ではなく、zuru source copy に対して測った。copy した `cmd/zuru` へ payload を `stdlib/` 以下に配置し、`//go:embed all:stdlib` を持つ一時 file を足して build し、同じ copy の baseline zuru binary と byte size を比較した。したがって増分には embedded data 本体、directory metadata、embed FS access code が含まれる。resolver 実装そのものの cost は含まない。

## 観測

corpus 集計:

```json
{
  "task_source_files": 11,
  "contract_fixtures": 83,
  "direct_stdlib_imports": [
    "errors",
    "fmt",
    "io",
    "io/fs",
    "os",
    "os/exec",
    "strings",
    "time"
  ],
  "source_only_imports": ["io/fs"],
  "observed_runtime_loads": ["io/fs"]
}
```

実際に使われた source-only closure:

| package | files | bytes |
| --- | ---: | ---: |
| `io/fs` | 9 | 30,489 |
| `internal/oserror` | 1 | 601 |
| total | 10 | 31,090 |

binary size:

| profile | seed | source bytes | embedded zuru | delta from baseline |
| --- | --- | ---: | ---: | ---: |
| actual-observed | `io/fs` | 31,090 | 20,229,837 | 46,926 |
| sensitivity-log | `io/fs`, `log` | 45,417 | 20,242,173 | 59,262 |
| sensitivity-database-sql | `io/fs`, `database/sql` | 338,792 | 20,541,301 | 358,390 |
| sensitivity-net-http | `io/fs`, `net/http` | 5,865,530 | 26,115,813 | 5,932,902 |

baseline zuru binary は 20,182,911 bytes だった。`payload_overhead` は actual-observed で 15,836 bytes、sensitivity-net-http で 67,372 bytes であり、raw source bytes より少し大きい。これには embed FS の directory metadata と access code が含まれる。build 時点や symbol 名による小さな変動はある。

## 解釈

現行 examples / contract fixture が direct に使う stdlib import は host-bound package が中心で、source-only direct import は `io/fs` だけだった。representative run の host-internal source load も `io/fs` だった。この範囲だけなら embedded source payload は小さく、bare binary 化の data cost は問題にならない。

ただしこれは「zuru 利用者は source-only stdlib をほとんど必要としない」という意味ではない。examples と contract tests が zuru の host-bound API 中心だからである。`net/http` のような一般的な package は closure が大きく、payload だけで binary size を約29%増やす。source-only package を全部埋め込む design は、少数 package bundle とは別の配布判断になる。

また、今回測ったのは source data を binary に入れる cost であり、embedded FS を minigo resolver の package source として使う implementation cost や correctness は含まない。特に host binding が type metadata のために source twin を読む現行挙動を完全に再現するには、direct source-only import 以外の source twin policy も必要である。

## 残っていること

- open question `runtime-go-toolchain-contract` は未決のまま残す。E2 からは、狭小 curated bundle は低 cost、general stdlib coverage は package selection 次第で数 MB 級、という費用構造だけが分かる。
- embedded stdlib を採る場合は、対象 package list、host-bound package の source twin policy、Go version ごとの payload 更新方法、resolver integration を決める必要がある。
- 決定前なので implementation TODO は追加しない。E2 の検証 task はこの report と experiment で完了とする。
