package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/podhmo/minigo"
)

type outcome struct {
	BaselineName       string   `json:"baseline_name"`
	ZuruName           string   `json:"zuru_name"`
	EffectOps          []string `json:"effect_ops"`
	WriteEffectCount   int      `json:"write_effect_count"`
	FileContent        string   `json:"file_content"`
	BaselineIsRelative bool     `json:"baseline_is_relative"`
	ZuruIsAbsolute     bool     `json:"zuru_is_absolute"`
	OK                 bool     `json:"ok"`
	Detail             string   `json:"detail,omitempty"`
}

type event struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

func main() {
	out, err := run()
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !out.OK {
		os.Exit(1)
	}
}

func run() (outcome, error) {
	repo, err := filepath.Abs("../..")
	if err != nil {
		return outcome{}, err
	}
	tmp, err := os.MkdirTemp("", "zuru-file-handle-effect-boundary-*")
	if err != nil {
		return outcome{}, err
	}
	defer os.RemoveAll(tmp)

	baseline, err := observeBaseline(tmp)
	if err != nil {
		return outcome{}, err
	}
	zuruName, ops, content, err := observeZuru(repo, tmp)
	if err != nil {
		return outcome{}, err
	}
	writeEffects := 0
	for _, op := range ops {
		if strings.Contains(op, "write") || strings.Contains(op, "sync") || strings.Contains(op, "truncate") {
			writeEffects++
		}
	}
	out := outcome{
		BaselineName:       baseline,
		ZuruName:           zuruName,
		EffectOps:          ops,
		WriteEffectCount:   writeEffects,
		FileContent:        content,
		BaselineIsRelative: baseline == "x.txt",
		ZuruIsAbsolute:     filepath.IsAbs(zuruName),
	}
	problems := []string{}
	if !out.BaselineIsRelative {
		problems = append(problems, "baseline minigo file facade did not preserve the spelled relative name")
	}
	if !out.ZuruIsAbsolute {
		problems = append(problems, "zuru patched constructor unexpectedly preserved the upstream facade")
	}
	if writeEffects != 0 {
		problems = append(problems, "returned-handle write unexpectedly emitted an effect")
	}
	if content != "hello" {
		problems = append(problems, "real file content mismatch: "+content)
	}
	out.OK = len(problems) == 0
	out.Detail = strings.Join(problems, "; ")
	return out, nil
}

func observeBaseline(tmp string) (string, error) {
	dir := filepath.Join(tmp, "baseline")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	src := `package main

import (
    "fmt"
    "os"
)

func Task() {
    f, err := os.OpenFile("x.txt", os.O_CREATE|os.O_WRONLY, 0644)
    if err != nil { panic(err) }
    defer f.Close()
    fmt.Println(f.Name())
    _, _ = f.WriteString("hello")
}
`
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	e := minigo.NewEngine(dir, minigo.WithWorkingDir(dir), minigo.WithOutput(&buf))
	if _, err := e.RunFile(context.Background(), path, "Task"); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()), nil
}

func observeZuru(repo, tmp string) (string, []string, string, error) {
	dir := filepath.Join(tmp, "zuru-fixture")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", nil, "", err
	}
	files := map[string]string{
		"go.mod": "module fixture.test/filehandle\n\ngo 1.27.0\n",
		"Taskfile.go": `//go:build task

package main

import (
    "os"
    "github.com/podhmo/zuru/task"
)

func Default() error {
    f, err := os.OpenFile("x.txt", os.O_CREATE|os.O_WRONLY, 0644)
    if err != nil { return err }
    defer f.Close()
    task.Log("name", f.Name())
    _, err = f.WriteString("hello")
    return err
}
`,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0644); err != nil {
			return "", nil, "", err
		}
	}
	bin := filepath.Join(tmp, "zuru")
	build := exec.Command("go", "build", "-o", bin, "./cmd/zuru")
	build.Dir = repo
	if out, err := build.CombinedOutput(); err != nil {
		return "", nil, "", fmt.Errorf("build zuru: %w\n%s", err, out)
	}
	cmd := exec.Command(bin, "run", "-f", filepath.Join(dir, "Taskfile.go"), "--trace-effects")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", nil, "", fmt.Errorf("zuru run: %w\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}
	name := ""
	ops := []string{}
	for _, line := range bytes.Split(bytes.TrimSpace(stdout.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev event
		if err := json.Unmarshal(line, &ev); err != nil {
			return "", nil, "", err
		}
		switch ev.Type {
		case "log":
			if msg, _ := ev.Data["message"].(string); strings.HasPrefix(msg, "name ") {
				name = strings.TrimPrefix(msg, "name ")
			}
		case "effect.start":
			if op, _ := ev.Data["op"].(string); op != "" {
				ops = append(ops, op)
			}
		}
	}
	content, err := os.ReadFile(filepath.Join(dir, "x.txt"))
	if err != nil {
		return "", nil, "", err
	}
	return name, ops, string(content), nil
}
