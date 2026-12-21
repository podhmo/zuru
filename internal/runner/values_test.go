package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/runtime"
)

func TestRuntimeBytesReadsCompactByteReslice(t *testing.T) {
	compact := runtime.BytesOf("abcdef")
	partial := compact.Reslice(1, 4, 0, nil, false)
	if !partial.CompactBytes() {
		t.Fatal("expected compact byte backing")
	}
	got, err := runtimeBytes(partial)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "bcd" {
		t.Fatalf("runtimeBytes() = %q, want %q", got, "bcd")
	}
}

func TestVirtualZeroSliceFormatsLogicalElements(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/virtualslice\n\ngo 1.27.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(dir, "zero.go")
	source := `package main

func Zeroes() []struct{} {
	return make([]struct{}, 4294967299)[:3]
}
`
	if err := os.WriteFile(filename, []byte(source), 0644); err != nil {
		t.Fatal(err)
	}

	v, err := minigo.NewEngine(dir).Run(context.Background(), filename, "Zeroes")
	if err != nil {
		t.Fatal(err)
	}
	slice, ok := v.(*runtime.Slice)
	if !ok {
		t.Fatalf("Zeroes() returned %T, want *runtime.Slice", v)
	}
	if !slice.Virtual() {
		t.Fatal("expected virtual zero-size element backing")
	}

	events, ok := eventValue(slice).([]any)
	if !ok {
		t.Fatalf("eventValue() returned %T, want []any", eventValue(slice))
	}
	if len(events) != 3 {
		t.Fatalf("eventValue() length = %d, want 3", len(events))
	}
	if formatted := formatSlice(slice); formatted == "[]" {
		t.Fatal("formatSlice() dropped virtual zero-size elements")
	}
}
