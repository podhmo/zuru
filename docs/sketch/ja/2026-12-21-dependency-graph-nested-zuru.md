# nested zuru subprocess を含む dependency graph 可視化

created: 2026-12-21

## 目的

subdirectory Taskfile を recursive zuru subprocess で呼ぶ構成を、in-process dependency graph と同じ d2 visualization に含められるかを検証する。あわせて、subdirectory task の現在の実装状態と graph 化するときの境界を確認する。

非目標:

- nested zuru event forwarding protocol の実装
- subprocess boundary を in-process dependency edge と同じ意味に見せること
- `task.Sh` や任意 shell wrapper 経由の zuru invocation の完全な検出
- side-effect-free な graph extraction の保証

## 結論

subdirectory task 自体は実装済みである。direct execution は `zuru run -f worker/Taskfile.go Build`、root task からの delegation は recursive zuru subprocess で行う。例は `examples/06-project-layout` にあり、典型的な形は次の通り。

```go
func Worker() error {
	return task.Run("zuru", "run", "-f", "worker/Taskfile.go", "Build")
}

func WorkerIn() error {
	return task.RunIn("worker", "zuru", "run", "-f", "Taskfile.go", "Build")
}
```

未実装なのは child JSONL event の parent stream への自動 forwarding である。これは open/TODO ではなく、初期 contract に入れないことが決定済みである。child JSONL は parent の `cmd.stdout` text として残るため、consumer が二段階 decode する形が現行 contract である。

この consumer-side decode で、recursive zuru subprocess を graph に含められた。converter は direct argv が `zuru run ...` の command を検出し、その `cmd.stdout` を child event stream として再帰的に parse する。child graph は d2 の nested container として描き、parent task から subprocess command node、command node から child explicit task へ boundary edge を張る。今回の experiment では zuru core の追加変更なしで実現できた。

重要な制約は、parent を `--dry-run` で実行すると subprocess 自体が skip され、child graph を観測できないことである。この場合でも delegation 自体は把握できるよう、converter は command node を残すが、実際には起動していないため boundary edge は `spawns` ではなく `planned` とする。fixture では最初の記録時だけ parent run を実実行し、child invocation に `zuru run --dry-run` を使う。これにより child 内の command/effect は skip しつつ child dependency graph を得られる。graph 変換に使う2回目は command replay なので child zuru process は再実行されない。ただし最初の capture では child zuru process の起動自体が real side effect なので、nested subprocess を含む graph extraction は最初から完全な dry-run ではない。

## 方法

実験コード: `experiments/dependency-graph-d2/`

再現条件:

- base branch: PR `#62` の dependency graph metadata 実装後
- Go: `go1.27.1 linux/amd64`
- d2: `v0.12.0`
- 実行日: 2026-12-21

実行:

```sh
cd experiments/dependency-graph-d2
go run . -d2 /path/to/d2 -out /tmp/zuru-dependency-graph
```

fixture では root `Default` が in-process dependency graph を実行した後、次の child zuru を起動する。harness は最初に parent run を `--record-commands command-trace.jsonl` 付きで実行し、変換対象の event stream には同じ fixture を `--replay-commands` で再実行した stdout を使う。

```sh
zuru run --dry-run -f worker/Taskfile.go WorkerDefault
```

child `worker/Taskfile.go` は `WorkerDefault -> WorkerBuild -> WorkerCompile("worker") -> WorkerGenerate` の nested dependency を持つ。converter は parent `cmd.start.data.argv` が direct `zuru run` の command だけを対象にし、`cmd.stdout` の各行を child JSONL として decode する。

生成された d2 source:

```d2
direction: right

n1: "Assets"
n2: "Build"
n3: "Compile(\"darwin\")"
n4: "Compile(\"linux\")"
n5: "Default"
n6: "Generate"
n7: "Test"
n8: "zuru run --dry-run -f worker/Taskfile.go WorkerDefault"
run1: "worker/Taskfile.go"
run1.n9: "WorkerBuild"
run1.n10: "WorkerCompile(\"worker\")"
run1.n11: "WorkerDefault"
run1.n12: "WorkerGenerate"

n1 -> n6: "parallel"
n2 -> n1: "parallel"
n2 -> n4: "parallel"
n3 -> n6: "parallel"
n4 -> n6: "parallel"
n5 -> n2: "parallel"
n5 -> n7: "parallel"
n5 -> n8: "spawns"
n7 -> n3: "serial"
n7 -> n4: "serial"
n8 -> run1.n11: "zuru run"
run1.n9 -> run1.n10: "parallel"
run1.n10 -> run1.n12: "parallel"
run1.n11 -> run1.n9: "parallel"
```

## 観測

root graph は 8 nodes / 11 edges だった。内訳は従来の 7 nodes / 9 dependency edges に、subprocess command node 1つと boundary edge 2本 (`spawns`, `zuru run`) が加わったものである。child graph は 4 nodes / 3 edges で、`worker/Taskfile.go` container 内に nested dependency DAG として描かれた。

parent/child は別 process であり、dependency key に使われる function address は両方で同じ値になり得る。そのため converter は internal node identity に `run_id` も含める。これは display には出さないが、別 run の node が衝突して graph が繋がらないことを防ぐ。

d2 では次の nested path 形式で container を作れた。child container の中でさらに recursive zuru subprocess が観測された場合も、同じ規則で `run1.run2` のような孫 container を作れる。

```d2
run1: "worker/Taskfile.go"
run1.n11: "WorkerDefault"
```

layout 3種はどれも render できたが見え方は異なる。`tala` は child container を縦に畳み込み読みやすい一方、全体が大きくなった。`elk` は child container も horizontal layer に乗るが全体が非常に wide になった。`dagre` はこの fixture では最も compact だったが、従来通り `Test` からの2本の serial edge label が近接して見えた。少なくとも nested container 込みでは layout 固定ではなく、形状に応じて `--layout` を選ぶほうがよい。

## 解釈

### boundary edge と dependency edge は分けるべきである

`task.Deps` の edge は dedup された in-process dependency invocation を意味する。一方、recursive zuru は別 process であり、dedup state、cancellation、span namespace、failure propagation を共有しない。`Default -> WorkerDefault` を直接 dependency edge に見せると、この意味差を隠す。command node を挟んで `spawns` / `zuru run` と明示するほうが、graph を読む人が process boundary を誤解しにくい。

### consumer-side decode は実用的だが heuristic である

現行 contract では child JSONL が確かに残るため、core を変えずに graph 化できる。ただし direct argv `zuru run` を見ているため、`task.Sh("zuru run ...")`、shell wrapper、別名 binary、PATH 解決前後の違いは検出できない。また `cmd.stdout` は現在 line-oriented に近い event だが、schema 上は巨大行の分割が許されている。将来分割された場合、単純に event 間へ newline を入れる再構成は壊れ得る。正式化するなら command output の chunked byte reconstruction contract か、zuru delegation を示す metadata が必要である。

### dry-run と nested subprocess の意味論は衝突する

in-process dependency graph は dry-run で観測できるが、recursive zuru graph は subprocess を起動しないと観測できない。`--dry-run` は command を skip するためである。child 側を `--dry-run` にしても parent 側の process spawn は発生する。したがって最初の capture を side-effect-free operation として売ることはできない。一方、record/replay は今回の fixture で検証できた。最初に `--record-commands` で subprocess stdout を記録すれば、2回目の `--replay-commands` event stream から同じ 8 nodes / 11 edges + child 4 nodes / 3 edges を復元できた。repeated inspection や converter development では replay が有効である。

### rejected alternatives

- **child event を parent stream に無修正で混入する**: 既存 decision が示す通り `run_id` / span ownership / ordering / failure propagation を曖昧にする。converter 側で container boundary を作るほうが実験として小さい。
- **child task を parent dependency node にflattenする**: process boundary と dedup/cancellation の意味差を隠す。
- **root Taskfile から subdir Taskfile を静的に辿る**: 呼び出しは普通の Go code / subprocess command なので static complete graph にはならない。
- **shell command line parsingまで行う**: experiment の対象を direct recursive zuru invocation に絞るほうが、誤検出と複雑さを抑えられる。

## 残っていること

- 正式化する場合、direct argv heuristic のままにするか、zuru delegation metadata / output reconstruction contract を schema に入れるかが未決。open question `dependency-graph-product-surface` に統合した。
- subdirectory delegation を stringly subprocess argv のままにするか、static resolution 可能な structured/typed surface にするかも未決。現行仕様の変更も選択肢から外さず、open question `static-subdirectory-task-delegation` に分離した。
- `task.Sh` 経由、wrapper 経由、複数 nested zuru の並行起動は未検証である。孫 zuru は unit test で nested container へ再帰的に接続できることを確認したが、intermediate child を `--dry-run` で実行するとその先の subprocess は skip され、graph はそこで打ち切られる。
- graph には task 名、引数、command argv が入る。secret を argv や task arg に直接入れた場合は graph artifact にも出るため、利用者は入力と同じ sensitivity で扱う必要がある。`events.jsonl` と `command-trace.jsonl` は command output を含み得るため、experiment harness ではどちらも `0600` で保存する。
