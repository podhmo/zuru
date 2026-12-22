package main

import "testing"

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
