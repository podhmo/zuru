package runner

import (
	"context"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"

	"github.com/podhmo/minigo/resolve"
)

func scanDeclaredClosure(entryFiles []string, resolver *resolve.GoScanResolver, bound map[string]bool) map[string]string {
	out := map[string]string{}
	seenFiles := map[string]bool{}
	var scanFile func(string)
	scanFile = func(file string) {
		abs, err := filepath.Abs(file)
		if err != nil || seenFiles[abs] {
			return
		}
		seenFiles[abs] = true
		f, err := parser.ParseFile(token.NewFileSet(), abs, nil, parser.ImportsOnly)
		if err != nil {
			return
		}
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			if _, done := out[path]; done {
				continue
			}
			if bound[path] {
				out[path] = "host-bound"
				continue
			}
			out[path] = "user-source"
			meta, err := resolver.Locate(context.Background(), filepath.Dir(abs), path)
			if err != nil || meta == nil {
				continue
			}
			for _, next := range meta.GoFiles {
				scanFile(next)
			}
		}
	}
	for _, file := range entryFiles {
		scanFile(file)
	}
	return out
}
