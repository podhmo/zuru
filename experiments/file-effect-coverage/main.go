package main

import (
	"context"
	"encoding/json"
	"fmt"
	"go/constant"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/runtime"
)

type outcome struct {
	Scenario            string   `json:"scenario"`
	OK                  bool     `json:"ok"`
	Error               string   `json:"error,omitempty"`
	BoundOSCount        int      `json:"bound_os_count"`
	FilesystemMutators  []string `json:"filesystem_mutators"`
	EnvironmentMutators []string `json:"environment_mutators"`
	Events              []string `json:"events"`
	WriteFileExists     bool     `json:"write_file_exists"`
	OpenFileExists      bool     `json:"open_file_exists"`
	Unexpected          string   `json:"unexpected,omitempty"`
}

type recorder struct {
	mu     sync.Mutex
	events []string
}

func (r *recorder) emit(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, s)
}

func (r *recorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

func main() {
	o := runScenario()
	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(o); err != nil {
		panic(err)
	}
	if o.Unexpected != "" {
		os.Exit(1)
	}
}

func runScenario() outcome {
	dir := writeFixture()
	boundProbe := minigo.NewEngine(dir)
	boundNames, _ := boundProbe.BoundSymbols("os")
	mutators := intersectSorted(boundNames, []string{
		"Chmod", "Create", "CreateTemp", "Link", "Mkdir", "MkdirAll", "MkdirTemp",
		"OpenFile", "Remove", "RemoveAll", "Rename", "Symlink", "Truncate", "WriteFile",
	})
	envMutators := intersectSorted(boundNames, []string{"Chdir", "Clearenv", "Setenv", "Unsetenv"})

	rec := &recorder{}
	e := minigo.NewEngine(dir, minigo.WithWorkingDir(dir), minigo.WithOutput(io.Discard))
	must(patchWriteFile(context.Background(), e, dir, rec))
	_, err := e.RunFile(context.Background(), filepath.Join(dir, "Taskfile.go"), "Task")
	o := outcome{
		Scenario:            "source-package-file-effect-coverage",
		OK:                  err == nil,
		Error:               errorString(err),
		BoundOSCount:        len(boundNames),
		FilesystemMutators:  mutators,
		EnvironmentMutators: envMutators,
		Events:              rec.snapshot(),
		WriteFileExists:     exists(filepath.Join(dir, "write.txt")),
		OpenFileExists:      exists(filepath.Join(dir, "openfile.txt")),
	}
	expect(&o, err == nil, "fixture failed: "+errorString(err))
	expect(&o, contains(o.Events, "writefile:start write.txt") && contains(o.Events, "writefile:ok write.txt"), "patched os.WriteFile was not observed through the source package")
	expect(&o, o.WriteFileExists, "patched os.WriteFile did not perform the real mutation")
	expect(&o, o.OpenFileExists, "unpatched os.OpenFile did not perform the real mutation")
	expect(&o, !containsPrefix(o.Events, "openfile"), "unpatched os.OpenFile unexpectedly emitted an event")
	expect(&o, contains(o.FilesystemMutators, "OpenFile") && contains(o.FilesystemMutators, "WriteFile"), "os mutation enumeration missed OpenFile/WriteFile")
	return o
}

func writeFixture() string {
	dir, err := os.MkdirTemp("", "zuru-file-effect-coverage-")
	must(err)
	files := map[string]string{
		"go.mod": "module fixture.test/effects\n\ngo 1.27.0\n",
		"Taskfile.go": `package main

import "fixture.test/effects/helper"

func Task() {
	helper.WriteSelected()
	helper.WriteUnpatched()
}
`,
		"helper/helper.go": `package helper

import "os"

func WriteSelected() {
	_ = os.WriteFile("write.txt", []byte("write"), 0644)
}

func WriteUnpatched() {
	f, err := os.OpenFile("openfile.txt", os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil { return }
	defer f.Close()
	_, _ = f.WriteString("openfile")
}
`,
	}
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		must(os.MkdirAll(filepath.Dir(path), 0755))
		must(os.WriteFile(path, []byte(src), 0644))
	}
	return dir
}

func patchWriteFile(ctx context.Context, e *minigo.Engine, base string, rec *recorder) error {
	pkg, err := e.Package(ctx, "os")
	if err != nil {
		return err
	}
	resolve := func(path string) string {
		if filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(base, path)
	}
	pkg.Globals.Set("WriteFile", &runtime.BuiltinFunc{Name: "os.WriteFile", Fn: func(v runtime.VMCaller, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 3 {
			return nil, fmt.Errorf("os.WriteFile needs 3 args, got %d", len(args))
		}
		path, err := runtimeString(args[0])
		if err != nil {
			return nil, err
		}
		data, err := runtimeBytes(args[1])
		if err != nil {
			return nil, err
		}
		perm, err := runtimeInt(args[2])
		if err != nil {
			return nil, err
		}
		rec.emit("writefile:start " + path)
		err = os.WriteFile(resolve(path), data, fs.FileMode(perm))
		if err != nil {
			rec.emit("writefile:error " + path)
		} else {
			rec.emit("writefile:ok " + path)
		}
		return errValue(err), nil
	}})
	return nil
}

func errValue(err error) runtime.Value {
	if err == nil {
		return runtime.NIL
	}
	return &runtime.GoValue{V: err}
}

func runtimeString(v runtime.Value) (string, error) {
	v = unwrapValue(v)
	if u, ok := v.(*runtime.UConst); ok {
		if u.V.Kind() == constant.String {
			return constant.StringVal(u.V), nil
		}
		return "", fmt.Errorf("not a string constant")
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("not a string: %T", v)
	}
	return s, nil
}

func runtimeBytes(v runtime.Value) ([]byte, error) {
	v = unwrapValue(v)
	switch x := v.(type) {
	case string:
		return []byte(x), nil
	case []byte:
		return x, nil
	case *runtime.Slice:
		out := make([]byte, len(x.Elems))
		for i, e := range x.Elems {
			n, err := runtimeInt(e)
			if err != nil {
				return nil, err
			}
			out[i] = byte(n)
		}
		return out, nil
	}
	rv := reflect.ValueOf(v)
	if rv.IsValid() && rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
		return rv.Bytes(), nil
	}
	return nil, fmt.Errorf("not bytes: %T", v)
}

func runtimeInt(v runtime.Value) (int64, error) {
	v = unwrapValue(v)
	if u, ok := v.(*runtime.UConst); ok {
		if u.V.Kind() == constant.Int {
			i, ok := constant.Int64Val(u.V)
			if ok {
				return i, nil
			}
		}
	}
	switch x := v.(type) {
	case int64:
		return x, nil
	case int:
		return int64(x), nil
	case int32:
		return int64(x), nil
	case uint64:
		return int64(x), nil
	}
	return 0, fmt.Errorf("not an int: %T", v)
}

func unwrapValue(v runtime.Value) runtime.Value {
	if n, ok := v.(*runtime.Named); ok {
		return n.V
	}
	return v
}

func intersectSorted(haystack, needles []string) []string {
	set := map[string]bool{}
	for _, x := range haystack {
		set[x] = true
	}
	var out []string
	for _, x := range needles {
		if set[x] {
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

func contains(xs []string, x string) bool {
	for _, item := range xs {
		if item == x {
			return true
		}
	}
	return false
}

func containsPrefix(xs []string, prefix string) bool {
	for _, item := range xs {
		if strings.HasPrefix(item, prefix) {
			return true
		}
	}
	return false
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func expect(o *outcome, ok bool, message string) {
	if !ok && o.Unexpected == "" {
		o.Unexpected = message
	}
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
