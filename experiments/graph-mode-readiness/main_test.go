package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

func TestScanTaskClassification(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want taskScan
	}{
		{
			name: "leading",
			src:  `package x; func Task() error { task.Deps(Build); task.Log("done"); return nil }`,
			want: taskScan{DependencyDeclarations: 1, LeadingDeclarations: 1, FrontLoaded: true},
		},
		{
			name: "repeated leading",
			src:  `package x; func Task() error { task.Deps(Build); task.Deps(Build); return nil }`,
			want: taskScan{DependencyDeclarations: 2, LeadingDeclarations: 2, FrontLoaded: true, RepeatedLeadingDeclarations: true},
		},
		{
			name: "late",
			src:  `package x; func Task() error { task.Log("start"); task.Deps(Build); return nil }`,
			want: taskScan{DependencyDeclarations: 1, LateDeclarations: 1},
		},
		{
			name: "control flow",
			src:  `package x; func Task() error { if enabled { task.Deps(Build) }; return nil }`,
			want: taskScan{DependencyDeclarations: 1, ControlFlowDeclarations: 1},
		},
		{
			name: "control flow then direct",
			src:  `package x; func Task() error { if enabled { task.Deps(Build) }; task.Deps(Test); return nil }`,
			want: taskScan{DependencyDeclarations: 2, ControlFlowDeclarations: 1, LateDeclarations: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, err := parser.ParseFile(token.NewFileSet(), "taskfile.go", tt.src, 0)
			if err != nil {
				t.Fatal(err)
			}
			fn := file.Decls[0].(*ast.FuncDecl)
			got := scanTask(fn, map[string]bool{"task": true})
			if got != tt.want {
				t.Fatalf("scan mismatch\ngot:  %#v\nwant: %#v", got, tt.want)
			}
		})
	}
}
