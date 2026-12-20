package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type event struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

type runResult struct {
	ExitCode     int      `json:"exit_code"`
	RunStatus    string   `json:"run_status,omitempty"`
	CmdStatuses  []string `json:"cmd_statuses,omitempty"`
	CmdErrorKind []string `json:"cmd_error_kind,omitempty"`
	StdoutText   []string `json:"stdout_text,omitempty"`
}

type traceEntry struct {
	Argv        []string `json:"argv"`
	StdinDigest string   `json:"stdin_digest,omitempty"`
	Stdout      string   `json:"stdout"`
	ExitCode    int      `json:"exit_code"`
}

func main() {
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	must(err)
	bin := filepath.Join(os.TempDir(), "zuru-command-replay-stdin-bin")
	build := exec.Command("go", "build", "-o", bin, "./cmd/zuru")
	build.Dir = repo
	if out, err := build.CombinedOutput(); err != nil {
		fatalf("build zuru: %v\n%s", err, out)
	}

	root, err := os.MkdirTemp("", "zuru-command-replay-stdin-*")
	must(err)
	defer os.RemoveAll(root)

	fmt.Println("experiment: command replay stdin")
	fmt.Printf("fixture_root: %s\n\n", root)

	streamingDir := writeFixture(root, "streaming", streamingSource, nil)
	printResult("streaming-normal", runZuru(bin, streamingDir, "run", "-f", filepath.Join(streamingDir, "Taskfile.go")))
	streamTrace := filepath.Join(streamingDir, "trace.jsonl")
	streamRecord := runZuru(bin, streamingDir, "run", "-f", filepath.Join(streamingDir, "Taskfile.go"), "--record-commands", streamTrace)
	printResult("streaming-record", streamRecord)
	printTraceSummary("streaming-record-trace", streamTrace)

	stringsDir := writeFixture(root, "strings", stringsSource("prefix-stdin"), nil)
	stringsTrace := filepath.Join(stringsDir, "trace.jsonl")
	printResult("strings-offset-record", runZuru(bin, stringsDir, "run", "-f", filepath.Join(stringsDir, "Taskfile.go"), "--record-commands", stringsTrace))
	printTraceSummary("strings-offset-trace", stringsTrace)
	fmt.Printf("strings-offset-expected-digest: sha256:%s\n\n", sha256Hex("stdin"))
	printResult("strings-offset-replay", runZuru(bin, stringsDir, "run", "-f", filepath.Join(stringsDir, "Taskfile.go"), "--replay-commands", stringsTrace))
	must(os.WriteFile(filepath.Join(stringsDir, "Taskfile.go"), []byte(stringsSource("prefix-other")), 0644))
	printResult("strings-changed-replay", runZuru(bin, stringsDir, "run", "-f", filepath.Join(stringsDir, "Taskfile.go"), "--replay-commands", stringsTrace))

	fileDir := writeFixture(root, "file", fileSource, map[string]string{"input.txt": "prefix-filein"})
	fileTrace := filepath.Join(fileDir, "trace.jsonl")
	printResult("seekable-file-offset-record", runZuru(bin, fileDir, "run", "-f", filepath.Join(fileDir, "Taskfile.go"), "--record-commands", fileTrace))
	printTraceSummary("seekable-file-trace", fileTrace)
	fmt.Printf("seekable-file-expected-digest: sha256:%s\n\n", sha256Hex("filein"))
	printResult("seekable-file-offset-replay", runZuru(bin, fileDir, "run", "-f", filepath.Join(fileDir, "Taskfile.go"), "--replay-commands", fileTrace))
}

const streamingSource = `//go:build task

package main

import (
    "io"
    "os"
    "os/exec"
)

// Default consumes streaming stdin.
func Default() error {
    r, w := io.Pipe()
    go func() {
        w.Write([]byte("streamin"))
        w.Close()
    }()
    cmd := exec.Command("cat")
    cmd.Stdin = r
    cmd.Stdout = os.Stdout
    err := cmd.Run()
    r.Close()
    return err
}
`

func stringsSource(input string) string {
	return `//go:build task

package main

import (
    "os"
    "os/exec"
    "strings"
)

// Default consumes the unread suffix of a strings.Reader.
func Default() error {
    r := strings.NewReader("` + input + `")
    prefix := make([]byte, len("prefix-"))
    r.Read(prefix)
    cmd := exec.Command("cat")
    cmd.Stdin = r
    cmd.Stdout = os.Stdout
    return cmd.Run()
}
`
}

const fileSource = `//go:build task

package main

import (
    "os"
    "os/exec"
)

// Default consumes the unread suffix of a seekable file.
func Default() error {
    f, err := os.Open("input.txt")
    if err != nil { return err }
    defer f.Close()
    if _, err := f.Seek(int64(len("prefix-")), 0); err != nil { return err }
    cmd := exec.Command("cat")
    cmd.Stdin = f
    cmd.Stdout = os.Stdout
    return cmd.Run()
}
`

func writeFixture(root, name, taskfile string, extra map[string]string) string {
	dir := filepath.Join(root, name)
	must(os.MkdirAll(dir, 0755))
	must(os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module fixture.test/"+name+"\n\ngo 1.27.0\n"), 0644))
	must(os.WriteFile(filepath.Join(dir, "Taskfile.go"), []byte(taskfile), 0644))
	for name, content := range extra {
		must(os.WriteFile(filepath.Join(dir, name), []byte(content), 0644))
	}
	return dir
}

func runZuru(bin, dir string, args ...string) runResult {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	res := runResult{ExitCode: 0}
	if exit, ok := err.(*exec.ExitError); ok {
		res.ExitCode = exit.ExitCode()
	} else if err != nil {
		fatalf("run zuru %v: %v stderr=%s", args, err, stderr.String())
	}
	for _, ev := range parseEvents(stdout.String()) {
		switch ev.Type {
		case "run.end":
			res.RunStatus = stringValue(ev.Data["status"])
		case "cmd.end":
			res.CmdStatuses = append(res.CmdStatuses, stringValue(ev.Data["status"]))
			if errObj, ok := ev.Data["error"].(map[string]any); ok {
				res.CmdErrorKind = append(res.CmdErrorKind, stringValue(errObj["kind"]))
			} else {
				res.CmdErrorKind = append(res.CmdErrorKind, "")
			}
		case "cmd.stdout":
			res.StdoutText = append(res.StdoutText, stringValue(ev.Data["text"]))
		}
	}
	return res
}

func parseEvents(output string) []event {
	var out []event
	s := bufio.NewScanner(strings.NewReader(output))
	for s.Scan() {
		var ev event
		if json.Unmarshal(s.Bytes(), &ev) == nil {
			out = append(out, ev)
		}
	}
	return out
}

func printResult(name string, res runResult) {
	data, _ := json.Marshal(res)
	fmt.Printf("%s: %s\n\n", name, data)
}

func printTraceSummary(name, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Printf("%s: unreadable: %v\n\n", name, err)
		return
	}
	var entries []traceEntry
	s := bufio.NewScanner(bytes.NewReader(data))
	for s.Scan() {
		var entry traceEntry
		if json.Unmarshal(s.Bytes(), &entry) == nil {
			entries = append(entries, entry)
		}
	}
	encoded, _ := json.Marshal(entries)
	fmt.Printf("%s: bytes=%d entries=%s\n\n", name, len(data), encoded)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

func must(err error) {
	if err != nil {
		fatalf("%v", err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
