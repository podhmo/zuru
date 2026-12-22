package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEvaluationSetCoversAIMatrix(t *testing.T) {
	cases, err := loadCases("cases")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range cases {
		seen[c.Matrix] = true
	}
	for _, letter := range []string{"A", "B", "C", "D", "E", "F", "G", "H", "I"} {
		if !seen[letter] {
			t.Fatalf("matrix %s has no case", letter)
		}
	}
}

func TestPrepareWorkspaceRecreatesExistingCaseWorkspace(t *testing.T) {
	root := t.TempDir()
	caseDir := filepath.Join(root, "case")
	if err := os.MkdirAll(filepath.Join(caseDir, "workspace"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseDir, "workspace", "initial.txt"), []byte("initial"), 0644); err != nil {
		t.Fatal(err)
	}
	c := evalCase{ID: "fresh", caseDir: caseDir}
	parent := filepath.Join(root, "work")

	workspace, err := prepareWorkspace(c, parent)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "stale.txt"), []byte("stale"), 0644); err != nil {
		t.Fatal(err)
	}

	workspace, err = prepareWorkspace(c, parent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("stale file remains or unexpected error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workspace, "initial.txt")); err != nil {
		t.Fatalf("initial file missing: %v", err)
	}
}
