# parallel command replay key と secret policy の検証

created: 2026-12-19

## 目的

open questions `parallel-command-replay-key` と `command-trace-secret-policy` を検証し、並列実行された subprocess を fake replay するときの key design と、record fixture に残す data policy を決める。

確認したいことは次の3つである。

- argv+dir+occurrence が並列 same-key command に足りるか
- `cmd.Env` の違いを key に入れると何が変わるか
- explicit fake label は初期実装で必要か

非目標:

- zuru 本体の final trace schema
- stdin pipe/streaming を含む complete な key implementation
- secret scan engine の設計
- filesystem effect の replay

## 結論

argv+dir+occurrence だけでは足りない。同じ argv/dir で並列実行され、`cmd.Env` だけが違う command を使った fixture では、30回の replay うち16回が正しい mapping、14回が role 入れ替わりになった。 occurrence queue は「同じ key の何回目か」だけを見るため、並列 command の logical identity を復元できない。

`FIXTURE_ROLE` を含む env-aware key にすると30/30で正しい mapping になった。explicit label key でも30/30で正しかった。したがって初期 key design は次にする。

1. canonical argv
2. normalized dir
3. stdin digest。stdin がある場合だけ使う
4. command identity に影響する env の canonical digest。少なくとも script が `cmd.Env` に明示した env は対象にする
5. 同一 key の repeated invocation には per-key occurrence counter

explicit fake label は初期必須にしない。env/stdin を含む canonical key で、Go semantics 上観測可能な入力の違いは大半区別できる。argv/dir/stdin/env が完全に同じ並列 command が異なる output を返す場合は、replay 側だけでは logical identity を推定できない。初期版はこの case を deterministic replay guaranteed case として扱わず、strict error または non-deterministic fixture として扱う。将来 zuru 固有 label を入れるとしても、direct `os/exec` と普通の Go source の両立が難しいため、利用実績を見てから設計する。

secret policy は次にする。

- stdout/stderr/exit code は replay semantics に必要なので fixture に verbatim で保存する
- そのため record fixture は sensitive artifact と見なす。自動 redaction を保証しない
- stdin と env は値ではなく canonical digest を key material として保存する。replay には値そのものが不要なので、secret 面を増やさない
- inherited environment を fixture に全量保存しない。script が `cmd.Env` に明示した値も key には使うが、fixture には digest を優先する
- fixture を commit する場合は利用者が内容を review/sanitize する。zuru は record mode が sensitive output を書くことを help/schema version に明示する

redaction を fixture 内の stdout/stderr に適用すると、control flow replay に必要な byte が変わり得る。したがって初期版は redaction filter を core value にせず、「fixture は sensitive」という ownership を明確にする。

## 方法

実験コード: `experiments/parallel-command-replay/`

再現条件:

- zuru branch: `devin/1797688838-open-questions-investigation`
- minigo: `v0.1.0`
- Go: `go1.27.1 linux/amd64`
- 実行日: 2026-12-19

実行:

```sh
cd experiments/parallel-command-replay
go run .
```

fixture は2つの script function を `VMCaller.Spawn` で並列実行する。両方とも `./fake-tool same` という同じ argv/dir を使うが、`cmd.Env` だけが `FIXTURE_ROLE=a` / `FIXTURE_ROLE=b` に分かれている。fake tool は role b をすぐ返し、role a を0.2秒遅らせるため、record trace では b の event が先、a の event が後になる。

replay 時には実 subprocess を実行しないため、実時間差は残らない。harness は replay lookup 前に0-2msの random yield を入れ、spawn 作成順への偶然の依存を避けた。これは replay scheduling を再現する仕組みではなく、key の脆さを観測するための攪拌である。

比較した key mode:

- `legacy`: argv+dir+occurrence
- `env`: argv+dir+`FIXTURE_ROLE`+occurrence
- `label`: argv+dir+`ZURU_FAKE_LABEL`+occurrence

## 観測

harness は全 assertion を満たし exit code 0 だった。

| mode | iterations | correct | swapped | other | 意味 |
| --- | ---: | ---: | ---: | ---: | --- |
| record | 1 | role b が先、role a が後に record された | — | — | 並列 command の completion order は argv identity を表さない |
| `legacy` | 30 | 16 | 14 | 0 | argv+dir+occurrence では role mapping が不安定 |
| `env` | 30 | 30 | 0 | 0 | env-aware key で logical identity を区別できた |
| `label` | 30 | 30 | 0 | 0 | explicit label でも区別できたが、今回の差分は env で十分だった |

`legacy` の example output は `a:b` / `b:a` で、script の見る stdout が入れ替わっていた。`env` / `label` の example output は `a:a` / `b:b` だった。

## 解釈

### occurrence は key の一部であって identity ではない

従来 experiment では serial な command 列だったため argv+dir+occurrence で足りた。しかし並列 execution では、同じ key の command が異なる env/stdin/logical role を持ち得る。record event の順序は completion/emission order であり、replay 時の invocation order と一致しない。occurrence counter は同一 identity の繰り返しを区別するものであって、異なる logical command を同一 key に潰してよい理由にはならない。

### env/stdin は identity material であって secret dump ではない

subprocess output は env と stdin に依存し得る。したがって replay key には必要である。一方、replay は実コマンドを実行しないので、env や stdin の値自体を fixture に残す必要はない。canonical digest だけで key matching はできる。値を残すのは debug 用途であり、初期版は secret surface を優先して digest にする。

`cmd.Env` が nil の場合、Go では host environment を継承する。全量を record すると secret と noise が増えるため、初期版では inherited env を fixture に dump しない。ただし `PATH` や `HOME` などに依存する command は replay 再現性が落ちることを contract に書く。zuru が観測できる explicit `cmd.Env` は canonical digest に含める。

### explicit label は初期 scope から外す

label は確かに strongest disambiguation だが、direct `os/exec` と普通の Go source を両立する surface がない。`ZURU_FAKE_LABEL` のような env carrier は実装上は動くが、Go compile 時の意味と zuru replay 時の意味がずれ、secret/redaction policy も複雑にする。初期版は canonical input key に限定し、同入力なのに別 output を返す command は deterministic replay の対象外とする。

### rejected alternatives

- **argv+dir+occurrence を正式 key にする**: 並列 same-argv command で role が入れ替わることを実験で確認した。
- **fixture に env/stdin を verbatim で保存する**: replay には不要で、secret surface だけ増える。
- **stdout/stderr を自動 redaction する**: redaction 済み output は control flow replay の input を変え得る。fixture は sensitive artifact として扱う。
- **explicit fake label を初期必須 API にする**: direct `os/exec` と Go source 互換の surface が重い。canonical key で足りる範囲を先に実装する。

## 残っていること

- zuru 本体の command trace schema に argv、normalized dir、stdin digest、explicit env digest、per-key occurrence、schema version を入れる。`TODO.md` に追加する。
- stdin が streaming pipe の場合の digest 化と、replay 時の reader 消費 semantics は未検証である。初期実装で unsupported にするか buffer するかを決める必要がある。
- inherited env に依存する command の再現性は限定的である。これは secret policy との tradeoff として document する。
- explicit label は初期実装しない。利用実績で必要性が確認されたら、Go source 互換を壊さない surface を再検討する。
