package main

import (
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
	input := "/tmp/work/repo/examples/x {\"ts\":\"2026-12-21T10:00:00.123Z\",\"run_id\":\"run-0123456789abcdef0123456789abcdef\"}\n  diagnostic log: /tmp/zuru-diagnostic-123.jsonl\n"
	got := normalizeOutput(input, "/tmp/work/repo")
	for _, unwanted := range []string{"/tmp/work/repo", "2026-12-21T10", "run-0123456789abcdef", "diagnostic-123"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("normalized output still contains %q: %s", unwanted, got)
		}
	}
	for _, want := range []string{"$REPO", "<timestamp>", "<run-id>", "zuru-diagnostic-<random>.jsonl"} {
		if !strings.Contains(got, want) {
			t.Errorf("normalized output lacks %q: %s", want, got)
		}
	}
}
