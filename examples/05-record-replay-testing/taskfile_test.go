//go:build task

package main

import "testing"

func TestClassifyOutput(t *testing.T) {
	cases := map[string]string{
		"fixture-ready": "ready branch",
		"":              "empty branch",
		"other":         "unexpected branch",
	}
	for input, want := range cases {
		if got := classifyOutput(input); got != want {
			t.Errorf("classifyOutput(%q) = %q, want %q", input, got, want)
		}
	}
}
