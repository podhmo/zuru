# Open questions

未解決の論点だけをここに残す。解決済み entry は [open-questions-archive.md](open-questions-archive.md) に移し、永続的な設計判断だけを [decisions.md](decisions.md) に記録する。現在の要求仕様は [design.md](design.md) に反映する。

## Open questions

- [ ] **bare-binary-release-linking**: release binary の static linking / libc 保障方針が未決。core runtime contract とは独立に、配布 artifact が target environment の libc/dynamic loader に依存してよいか、gorelease/build matrix で static binary を保証するかを決める。証拠: [bare binary exploration run2](../sketch/ja/2026-12-20-bare-binary-exploration-run2.md)。
- [ ] **dependency-graph-product-surface**: dependency graph visualization を正式化するか、する場合の surface が未決。選択肢は external JSONL-to-d2 converter のままにする、`zuru graph` command にする、graph artifact event を JSONL schema に足す、のいずれかまたは併用。observed execution graph である制約、recursive zuru subprocess boundary を argv heuristic で扱うか delegation/output reconstruction metadata を schema に入れるかも併せて決める。証拠: [dependency graph の d2 可視化実験](../sketch/ja/2026-12-21-dependency-graph-d2.md)、[nested zuru subprocess を含む可視化](../sketch/ja/2026-12-21-dependency-graph-nested-zuru.md)。
- [ ] **static-subdirectory-task-delegation**: subdirectory task delegation を `task.Run("zuru", "run", "-f", "worker/Taskfile.go", "Build")` のような stringly subprocess argv で表す現行形のままにするか、file/task reference を static に解決できる structured/typed surface を設けるかが未決。現行仕様の変更も選択肢とし、static resolution で `zuru list` / validation / graph metadata / rename 追従をどこまで保証するか、recursive zuru process isolation と dynamic escape hatch をどう両立させるかを API design として決める。証拠: [nested zuru subprocess を含む可視化](../sketch/ja/2026-12-21-dependency-graph-nested-zuru.md)。
