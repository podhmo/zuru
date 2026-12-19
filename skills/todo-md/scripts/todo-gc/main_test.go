package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const header = "# TODO archive\n\n> note\n"

func lines(s ...string) string { return strings.Join(s, "\n") + "\n" }

func TestGC(t *testing.T) {
	cases := []struct {
		name        string
		todo        string
		archive     string
		wantTODO    string
		wantArchive string
		wantWarn    int
	}{
		{
			name: "subtree is split into one line per item",
			todo: lines(
				"# TODO",
				"",
				"- [x] **A**: one",
				"  two.",
				"  - [x] **B**: b",
				"  - [x] **C**: c",
				"    - [x] **D**: d",
				"  - 完了の条件: done",
				"- [ ] **E**: e",
			),
			archive:  header,
			wantTODO: lines("# TODO", "", "- [ ] **E**: e"),
			wantArchive: header + lines(
				"",
				"- [x] **A**: one two.",
				"- [x] A > **B**: b",
				"- [x] A > **C**: c",
				"- [x] A > C > **D**: d",
				"- A > 完了の条件: done",
			),
		},
		{
			name: "done children leave an open parent in place",
			todo: lines(
				"- [-] **P**: p",
				"  - [x] MVP: first",
				"  - [ ] later",
				"  - 完了の条件: stays",
			),
			archive: header,
			wantTODO: lines(
				"- [-] **P**: p",
				"  - [ ] later",
				"  - 完了の条件: stays",
			),
			wantArchive: header + lines("", "- [x] P > MVP: first"),
		},
		{
			name:        "open-only input is preserved",
			todo:        lines("## To Be Implemented", "", "", "- [ ] **E**: e"),
			archive:     header,
			wantTODO:    lines("## To Be Implemented", "", "", "- [ ] **E**: e"),
			wantArchive: header,
		},
		{
			name:        "done item with an open child is kept and reported",
			todo:        lines("- [x] **P**: p", "  - [ ] open"),
			archive:     header,
			wantTODO:    lines("- [x] **P**: p", "  - [ ] open"),
			wantArchive: header,
			wantWarn:    1,
		},
		{
			name:        "blank lines left behind are collapsed",
			todo:        lines("## To Be Implemented", "", "- [x] **A**: a", "", "- [ ] **B**: b"),
			archive:     header,
			wantTODO:    lines("## To Be Implemented", "", "- [ ] **B**: b"),
			wantArchive: header + lines("", "- [x] **A**: a"),
		},
		{
			name: "pre-existing archive entries are preserved",
			todo: lines("- [x] **new**: n", "- [ ] **E**: e"),
			archive: header + lines(
				"",
				"- [x] **A**: wrapped",
				"  text",
				"  - [x] **B**: legacy nested entry",
				"> parent: P › Q",
			),
			wantTODO: lines("- [ ] **E**: e"),
			wantArchive: header + lines(
				"",
				"- [x] **A**: wrapped",
				"  text",
				"  - [x] **B**: legacy nested entry",
				"> parent: P › Q",
				"",
				"- [x] **new**: n",
			),
		},
		{
			name:        "blank line before an open child keeps the done parent in place",
			todo:        lines("- [x] **P**: p", "", "  - [ ] open"),
			archive:     header,
			wantTODO:    lines("- [x] **P**: p", "", "  - [ ] open"),
			wantArchive: header,
			wantWarn:    1,
		},
		{
			name: "blank line before a done child keeps its chain",
			todo: lines(
				"- [-] **P**: p",
				"",
				"  - [x] **C**: c",
				"",
				"  - [ ] **D**: d",
				"- [ ] **E**: e",
			),
			archive: header,
			wantTODO: lines(
				"- [-] **P**: p",
				"",
				"  - [ ] **D**: d",
				"- [ ] **E**: e",
			),
			wantArchive: header + lines("", "- [x] P > **C**: c"),
		},
		{
			name: "done items under a note are swept",
			todo: lines(
				"- [-] **P**: p",
				"  - 完了の条件: all of",
				"    - [x] **C**: c",
				"    - [ ] **D**: d",
			),
			archive: header,
			wantTODO: lines(
				"- [-] **P**: p",
				"  - 完了の条件: all of",
				"    - [ ] **D**: d",
			),
			wantArchive: header + lines("", "- [x] P > 完了の条件 > **C**: c"),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := GC(c.todo, c.archive)
			if got.TODO != c.wantTODO {
				t.Errorf("TODO:\n%s\nwant:\n%s", got.TODO, c.wantTODO)
			}
			if got.Archive != c.wantArchive {
				t.Errorf("archive:\n%s\nwant:\n%s", got.Archive, c.wantArchive)
			}
			if len(got.Warnings) != c.wantWarn {
				t.Errorf("warnings = %q, want %d", got.Warnings, c.wantWarn)
			}
			again := GC(got.TODO, got.Archive)
			if again.TODO != got.TODO || again.Archive != got.Archive || again.Moved != 0 {
				t.Errorf("second run changed the files:\n%s", again.Archive)
			}
		})
	}
}

func TestTitle(t *testing.T) {
	for in, want := range map[string]string{
		"**Bold** (link): text": "Bold",
		"MVP: rest":             "MVP",
		"MVP：全角":                "MVP",
		"plain text":            "plain text",
	} {
		if got := title(in); got != want {
			t.Errorf("title(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRunKeepsTODOWhenArchiveWriteFails(t *testing.T) {
	dir := t.TempDir()
	todoPath := filepath.Join(dir, "TODO.md")
	archivePath := filepath.Join(dir, "TODO-archive.md")
	todo := lines("- [x] **A**: a", "- [ ] **B**: b")
	if err := os.WriteFile(todoPath, []byte(todo), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, []byte(header), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := writeFile
	t.Cleanup(func() { writeFile = orig })
	errDisk := errors.New("disk full")
	writeFile = func(name string, data []byte, perm os.FileMode) error {
		if name == archivePath {
			return errDisk
		}
		return orig(name, data, perm)
	}
	if err := run(dir, true); !errors.Is(err, errDisk) {
		t.Fatalf("run = %v, want %v", err, errDisk)
	}
	got, err := os.ReadFile(todoPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != todo {
		t.Errorf("TODO.md was rewritten although the archive write failed:\n%s", got)
	}
}

func TestRunFilesAcceptsCustomMarkdownPair(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "open-questions.md")
	archivePath := filepath.Join(dir, "open-questions-archive.md")
	input := lines("- [x] **Q**: decided", "- [ ] **R**: open")
	if err := os.WriteFile(inputPath, []byte(input), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, []byte(header), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runFiles(inputPath, archivePath, true); err != nil {
		t.Fatal(err)
	}
	gotInput, err := os.ReadFile(inputPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotInput) != lines("- [ ] **R**: open") {
		t.Errorf("input:\n%s", gotInput)
	}
	gotArchive, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotArchive) != header+lines("", "- [x] **Q**: decided") {
		t.Errorf("archive:\n%s", gotArchive)
	}
}

func TestRunFilesCreatesMissingArchiveWhenSweeping(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "TODO.md")
	archivePath := filepath.Join(dir, "TODO-archive.md")
	if err := os.WriteFile(inputPath, []byte(lines("- [x] **A**: a", "- [ ] **B**: b")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runFiles(inputPath, archivePath, true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "- [x] **A**: a\n" {
		t.Errorf("archive:\n%s", got)
	}
}
