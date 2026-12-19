# zuru prototype implementation report

created: 2026-12-19

## 目的

2026-12-19 の prototype implementation で、design の stage 1-5 のうち何が動き、どこが残っているかを session 外でも追えるようにする。あわせて minigo embedding guide への feedback を記録する。

## 実装済み

| 領域 | 状態 |
| --- | --- |
| foundation | `list` / `run` / JSONL lifecycle / explicit file set / logical load trace |
| output capture | `fmt` output、direct `os.Stdout` / `os.Stderr` write、`task.Log` |
| command boundary | `task.Sh` / `Run` / `RunIn` / `Output`、direct `exec.Command` / `CommandContext` |
| dry-run | observed command、selected os mutator の skipped event |
| dependencies | `Deps` / `SerialDeps` / `F`、dedup、cycle error、graph event |
| cancellation | SIGINT/SIGTERM、observed command、`cancelled` statusで stream close |
| command trace | `--record-commands` / `--replay-commands`、strict unmatched error |
| hardening contracts | module-less execution、Taskfile cwd、version metadata、independent run isolation、init mode |

## 確認した bug と修正

- dependency 並行実行で event seq が逆行しえた。emitter の seq 採番を write lock 内へ移した。
- `task.Log` で typed nil error が pointer 風 object、untyped nil が `{}` になっていた。`runtime.Nil` / `TypedNil` / `IfaceNil` を `<nil>` として render するようにした。

## 残っている制限

- builtin `print` / `println` は minigo#1566 の upstream 判断待ちで capture 保証外。
- `exec.Cmd` proxy は主要 surface (`Run`, `Start`, `Wait`, `Output`, `CombinedOutput`, `Dir`, `Env`, `Stdin`, `Stdout`, `Stderr`) に限定する。pipe API、`Process` / `ProcessState`、platform-specific fields は未対応だが、silent fallback ではなく `no member ...` error になる。
- filesystem effect は central hook がないため selected mutator coverage にとどまる。
- command replay key は argv+dir+occurrence。同一 key の並行 command、stdin/env を含む key、secret redaction/retention は未確定。
- 旧 format で記録された `CombinedOutput` fixture だけは stdout+stderr fallback になる。現行 fixture は `capture:"combined"` と combined byte stream を持つ。

## minigo-agent-guide への feedback

役に立った点:

- `examples/task-run` が dependency scheduler の canonical shape として十分に機能した。特に `VMCaller.Spawn`、dedup state、cycle detection、`task.F` の `RetainsArgs` は example を写すことで short-circuit できた。
- `GoCompatibleInit` / `LazyInit` の区別を先に固定できたため、`list` を static parse、`run` を Go compatible execution に分ける実装がぶれなかった。

改善余地:

- embedding guide に「bound stdlib package の symbol interception」 playbook があるとよい。zuru は `Engine.BoundOf("os")` / `BoundOf("os/exec")` の `Globals.Set` で `Stdout` / `Stderr` / `Command` / `CommandContext` / selected mutator を差し替えたが、この方法が host-internal load (`io/fs`) を生じること、patch timing が load trace に見えることは guide だけでは判断しにくかった。
- host intrinsic が script value を人間向け文字列にするときの nil representation は guide か API doc に例があるとよい。`nil` は Go nil interface ではなく `runtime.Nil` / `TypedNil` / `IfaceNil` として届くため、単に `fmt.Sprint` すると `{}` や pointer 風 object になる。
- facade/proxy host object (`*os.File` や `*exec.Cmd` に見せる object) の最小パターンは output interception experiment にあるが、embedding guide から辿れると次回の実装が速い。特に `APIType`、embedded field、`UnwrapHost` の役割は参照先が欲しい。

## upstream feedback issues

zuru implementation で必要になった minigo 側の機能は次の issue に分けた。

- [minigo#1566](https://github.com/podhmo/minigo/issues/1566): builtin `print` / `println` が `WithOutput` に capture されない既存 issue
- [minigo#1567](https://github.com/podhmo/minigo/issues/1567): engine-controlled stderr output
- [minigo#1568](https://github.com/podhmo/minigo/issues/1568): captured script output の execution identity / task attribution
- [minigo#1569](https://github.com/podhmo/minigo/issues/1569): logical package load / initialization tracing hook
- [minigo#1570](https://github.com/podhmo/minigo/issues/1570): filesystem effect interception hook

## 解釈

prototype としては design の主線は一通り動く状態に入った。残りは「さらに互換 surface を広げる」よりも、minigo upstream の output/package hook、replay key policy、filesystem effect coverage policy を先に設計した方がよい。これらを zuru 側 workaround で埋めると、agent-first contract より Go compatibility の partial emulation が増えて保守点が不明確になるためである。
