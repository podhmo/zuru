# command replay stdin streaming semantics の比較

created: 2026-12-20

## 目的

open question `command-replay-stdin-streaming` を検証し、streaming pipe の stdin を replay key digest にどう載せるかを決める。あわせて、reader の未読 suffix、rewind、大きい input の memory cost、record/replay mode と通常実行の違いを確認する。

非目標:

- stdin の値そのものを fixture に保存すること
- command output streaming を realtime replay すること
- `os/exec` pipe API の coverage 拡大
- replay key schema version の互換 migration

## 結論

rewind できない streaming reader は record/replay では unsupported strict error にする。command を start する前に key を確定できないためである。通常実行では streaming stdin をそのまま使える。

digest 対象は reader の現在位置から EOF までの未読 suffix とする。`bytes.Buffer` / `bytes.Reader` / `strings.Reader` では reader を進めず digest 化する。seekable reader では現在位置から EOF までを stream hash し、元の位置へ rewind する。seekable input 全体を memory buffer にはしない。record/replay では入力サイズに比例した read cost を1回受け入れる。

## 方法

実験コード: `experiments/command-replay-stdin/`

再現条件:

- base branch: `devin/1797746500-os-exit-propagation`
- Go: `go1.27.1 linux/amd64`
- 実行日: 2026-12-20

実行:

```sh
cd experiments/command-replay-stdin
go run .
```

fixture は `io.Pipe` を使う streaming stdin、7 byte 読み進めた `strings.Reader`、7 byte へ seek した file input を使う。harness は通常実行、record、replay、変更 input に対する replay failure、trace 内 `stdin_digest` を JSON で出す。

## 観測

### streaming pipe

通常実行では `cat` が `streamin` を受け取り、run/command とも success だった。

record mode では zuru exit 1、`cmd.end` は `kind:"replay"` error になり、stdout event は出なかった。trace file は 0 byte で、実行不能な command は fixture に記録されなかった。

### buffered reader の未読 suffix

`strings.NewReader("prefix-stdin")` を `len("prefix-")` だけ読み進めて `cat` に渡すと、record output は `stdin`、trace の `stdin_digest` は `sha256("stdin")` と一致した。replay も success で、input を `prefix-other` に変えると `kind:"replay"` error になった。

### seekable file の未読 suffix

`input.txt` の `prefix-filein` を `len("prefix-")` へ seek して `cat` に渡すと、record output は `filein`、trace の `stdin_digest` は `sha256("filein")` と一致した。digest 計算後に file position が元へ戻っているため、command は prefix ではなく未読 suffix を受け取った。replay でも同じ output `filein` を得た。

## 解釈

### replay key は execution 前に必要である

replay mode は実コマンドを実行せず fixture lookup するため、command start 前に argv/dir/stdin/env/occurrence から key を確定する必要がある。streaming reader を実際に読まなければ digest を計算できず、読めば command に渡す bytes を消費する。この両立できない操作を暗黙に行わないほうがよい。

### streaming reader を内部 buffer しない

streaming reader を事前に全部読み、別 reader に差し替える実装は possible だが、semantics を変える。pipe writer の blocking timing、reader type、backpressure、memory usage が変わり、無限または大きい stream では command を開始できない。record/replay は test infrastructure であり、実 command execution を忠実に観測するほうが重要なので、暗黙 buffer は採用しない。

### seekable reader は hash して rewind できる

seekable reader は現在位置を保存し、EOF まで streaming hash して元の位置へ戻せる。値を fixture に保存せず、reader も消費しない。read cost は入力サイズに比例するが、record/replay は opt-in の test infrastructure なので、memory に全量載せるより時間 cost を選ぶ。既に memory 上にある `bytes` / `strings` reader は未読 suffix を直接 digest 化する。

### strict error にしても通常実行は妨げない

streaming stdin は replay key にできないだけで、普通の command input としては valid である。通常実行では record/replay key を必要としないため、そのまま実行する。record/replay mode では command を実行せず `kind:"replay"` にし、partial fixture や false success を残さない。

### main prototype との比較

main の先行 prototype には既に、buffered/seekable reader の digest と non-rewindable streaming reader の strict error が入っていた。今回の検証はその semantics を採用し、通常実行では streaming stdin が使えること、record では command が実行されず partial fixture が残らないこと、digest が未読 suffix になることを確認した。一方、prototype は generic seekable reader を `io.ReadAll` で全量 memory に読んでいた。この change では semantics を変えず、hash 計算だけ streaming化して memory cost を下げる。

### rejected alternatives

- **streaming reader を buffer して digest 化する**: reader type/timing/backpressure を変え、大きい stream で memory を使う。
- **digest を command execution と並行して計算する**: replay mode では execution 前に fixture lookup できない。record と replay で key timing が違うと同じ command を表せない。
- **streaming stdin を key から外す**: 入力が違う command を同じ fixture に誤配する。
- **fixed size limit まで buffer する**: limit 以下と以上で semantics が変わり、limit 自体が新しい互換問題になる。
- **stdin の値を fixture に保存する**: replay matching には digest で足り、secret surface だけ増える。

## 残っていること

- 実装、regression test、design、agent guide、open question への反映はこの change に含める。
- 大きい stdin の hash cost をfixture化するか、record 時の progress/cancellation UX を改善するかは必要になってから考える。現時点では追加 TODO は作らない。
