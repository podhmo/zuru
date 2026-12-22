package main

import "testing"

func TestIsStdlibImport(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"fmt", true},
		{"io/fs", true},
		{"github.com/podhmo/zuru/task", false},
		{"example.com/x/y", false},
	}
	for _, tt := range tests {
		if got := isStdlibImport(tt.path); got != tt.want {
			t.Errorf("isStdlibImport(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

func TestMeasureProfileAllowsEmptyClosure(t *testing.T) {
	profile, err := measureProfile("empty", nil, map[string]packageInfo{}, t.TempDir(), 12345, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if profile.EmbeddedZuruBinaryBytes != 12345 || profile.EmbeddingDeltaBytes != 0 || profile.PayloadOverheadBytes != 0 {
		t.Fatalf("empty closure profile mismatch: %#v", profile)
	}
}

func TestParseImportsFromSource(t *testing.T) {
	src := []byte(`package main

import (
	"fmt"
	"io/fs"
)
`)
	got, err := parseImports("fixture.go", src)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"fmt", "io/fs"}
	if len(got) != len(want) {
		t.Fatalf("imports = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("imports = %#v, want %#v", got, want)
		}
	}
}
