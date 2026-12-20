# Open questions

未解決の論点だけをここに残す。解決済み entry は [open-questions-archive.md](open-questions-archive.md) に移し、永続的な設計判断だけを [decisions.md](decisions.md) に記録する。現在の要求仕様は [design.md](design.md) に反映する。

## Open questions

- [ ] **bare-binary-runtime-boundary**: zuru binary をどこまで self-contained にするかが未決。現行 implementation は module-less Taskfile でも interpreter load 時に `go env GOROOT` を必要とし、Go toolchain のない container では `list` / `run` が load error になる。Go toolchain prerequisite を explicit contract として install/help/doctor で保証するのか、stdlib/source resolution を含む bundled runtime artifact を目指すのかを決める。あわせて release binary の static linking / libc 方針を決める。証拠: [bare binary exploration run2](../sketch/ja/2026-12-20-bare-binary-exploration-run2.md)。
