package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadExamplesIndexMatchesCommandSpecs(t *testing.T) {
	examples, intro, err := readExamplesIndex(filepath.Join("..", "..", "..", "examples", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(examples) == 0 {
		t.Fatal("no examples parsed")
	}
	if !strings.Contains(intro, "ZURU_REPORT_FORMAT=text") {
		t.Fatalf("intro does not explain text captures: %q", intro)
	}
	for i, ex := range examples {
		if ex.N != i+1 {
			t.Errorf("example %d has number %d", i+1, ex.N)
		}
		if len(commandSpecs[ex.Dir]) == 0 {
			t.Errorf("%s has no command capture spec", ex.Dir)
		}
	}
}

func TestNormalizeOutputRemovesTransientValues(t *testing.T) {
	input := "/tmp/work/repo/examples/x {\"ts\":\"2026-12-21T10:00:00.123Z\",\"run_id\":\"run-0123456789abcdef0123456789abcdef\"}\n  run record: /tmp/work/repo/.zuru/runs/run-0123456789abcdef0123456789abcdef.jsonl\n"
	got := normalizeOutput(input, "/tmp/work/repo")
	for _, unwanted := range []string{"/tmp/work/repo", "2026-12-21T10", "run-0123456789abcdef"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("normalized output still contains %q: %s", unwanted, got)
		}
	}
	for _, want := range []string{"$REPO", "<timestamp>", "<run-id>", "$REPO/.zuru/runs/<run-id>.jsonl"} {
		if !strings.Contains(got, want) {
			t.Errorf("normalized output lacks %q: %s", want, got)
		}
	}
}

func TestPrepareOutputDirRefusesUnmarkedNonEmptyDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := prepareOutputDir(dir); err == nil {
		t.Fatal("prepareOutputDir succeeded for an unmarked non-empty directory")
	}
	if _, err := os.Stat(filepath.Join(dir, "keep.txt")); err != nil {
		t.Fatalf("unrelated file was removed: %v", err)
	}
}

func TestPrepareOutputDirReplacesMarkedDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeOutputMarker(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stale.txt"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := prepareOutputDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("stale generated file still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, outputMarker)); err != nil {
		t.Fatalf("output marker missing: %v", err)
	}
}
