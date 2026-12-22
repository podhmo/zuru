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
	"sync"

	"github.com/podhmo/minigo"
)

type result struct {
	DirectNonMainExitCode                 int    `json:"direct_non_main_exit_code"`
	DirectNonMainTaskSucceeded            bool   `json:"direct_non_main_task_succeeded"`
	VirtualCWDInitialIsRoot               bool   `json:"virtual_cwd_initial_is_root"`
	VirtualCWDChangedToWorker             bool   `json:"virtual_cwd_changed_to_worker"`
	VirtualCWDPersistsAfterCall           bool   `json:"virtual_cwd_persists_after_call"`
	NewSessionCWDResetsToRoot             bool   `json:"new_session_cwd_resets_to_root"`
	ParallelSameSessionReadA              string `json:"parallel_same_session_read_a"`
	ParallelSameSessionReadB              string `json:"parallel_same_session_read_b"`
	ParallelSameSessionReadsOwnFiles      bool   `json:"parallel_same_session_reads_own_files"`
	ParallelSameSessionParentCWDUnchanged bool   `json:"parallel_same_session_parent_cwd_unchanged"`
	ParallelForkedSessionsReadA           string `json:"parallel_forked_sessions_read_a"`
	ParallelForkedSessionsReadB           string `json:"parallel_forked_sessions_read_b"`
	ParallelForkedSessionsReadOwnFiles    bool   `json:"parallel_forked_sessions_read_own_files"`
	ParallelForkedSessionsParentCWDStable bool   `json:"parallel_forked_sessions_parent_cwd_stable"`
}

const nonMainTaskfile = `//go:build task

package worker

import "github.com/podhmo/zuru/task"

// Build builds from a non-main package.
func Build() error {
	task.Log("built")
	return nil
}
`

const cwdScript = `package main

import "os"

func Getwd() string {
	wd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	return wd
}

func ChdirAndGetwd(dir string) string {
	if err := os.Chdir(dir); err != nil {
		panic(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	return wd
}
`

const parallelCWDScript = `package main

import (
	"os"
	"sync"
)

func parallelWorker(label string, dir string, ready chan<- bool, release <-chan bool, results chan<- string) {
	if err := os.Chdir(dir); err != nil {
		results <- "chdir error:" + dir
		return
	}
	ready <- true
	<-release
	data, err := os.ReadFile("shared.txt")
	if err != nil {
		results <- "read error:" + dir
		return
	}
	results <- label + "=" + string(data)
}

// ParallelRead makes two sibling workers chdir before either reads the same
// relative filename, so shared cwd state cannot accidentally stay correct.
func ParallelRead(dirA string, dirB string) string {
	release := make(chan bool)
	ready := make(chan bool, 2)
	results := make(chan string, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		parallelWorker("A", dirA, ready, release, results)
	}()
	go func() {
		defer wg.Done()
		parallelWorker("B", dirB, ready, release, results)
	}()
	<-ready
	<-ready
	close(release)
	wg.Wait()
	first := <-results
	second := <-results
	return first + "|" + second
}

func ChdirRead(dir string) string {
	if err := os.Chdir(dir); err != nil {
		return "chdir error:" + dir
	}
	data, err := os.ReadFile("shared.txt")
	if err != nil {
		return "read error:" + dir
	}
	return string(data)
}

func Getwd() string {
	wd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	return wd
}
`

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	zuru := "zuru"
	if len(os.Args) > 1 {
		zuru = os.Args[1]
	}
	res, err := measure(zuru)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}

func measure(zuru string) (result, error) {
	var res result
	directCode, directOK, err := measureDirectNonMain(zuru)
	if err != nil {
		return res, err
	}
	res.DirectNonMainExitCode = directCode
	res.DirectNonMainTaskSucceeded = directOK

	cwdRes, err := measureVirtualCWD()
	if err != nil {
		return res, err
	}
	res.VirtualCWDInitialIsRoot = cwdRes.initialIsRoot
	res.VirtualCWDChangedToWorker = cwdRes.changedToWorker
	res.VirtualCWDPersistsAfterCall = cwdRes.persistsAfterCall
	res.NewSessionCWDResetsToRoot = cwdRes.newSessionResets

	parallelRes, err := measureParallelCWD()
	if err != nil {
		return res, err
	}
	res.ParallelSameSessionReadA = parallelRes.sameA
	res.ParallelSameSessionReadB = parallelRes.sameB
	res.ParallelSameSessionReadsOwnFiles = parallelRes.sameReadsOwn()
	res.ParallelSameSessionParentCWDUnchanged = parallelRes.sameParentCWDUnchanged
	res.ParallelForkedSessionsReadA = parallelRes.forkedA
	res.ParallelForkedSessionsReadB = parallelRes.forkedB
	res.ParallelForkedSessionsReadOwnFiles = parallelRes.forkedReadsOwn()
	res.ParallelForkedSessionsParentCWDStable = parallelRes.forkedParentCWDStable
	return res, nil
}

func measureDirectNonMain(zuru string) (int, bool, error) {
	dir, err := os.MkdirTemp("", "zuru-nonmain-")
	if err != nil {
		return -1, false, err
	}
	defer os.RemoveAll(dir)
	taskfile := filepath.Join(dir, "Taskfile.go")
	if err := os.WriteFile(taskfile, []byte(nonMainTaskfile), 0644); err != nil {
		return -1, false, err
	}
	cmd := exec.Command(zuru, "--format=jsonl", "run", "-f", taskfile, "Build")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		exit, ok := runErr.(*exec.ExitError)
		if !ok {
			return -1, false, runErr
		}
		code = exit.ExitCode()
	}
	succeeded, err := taskSucceeded(stdout.Bytes(), "Build")
	if err != nil {
		return -1, false, err
	}
	return code, succeeded, nil
}

func taskSucceeded(output []byte, taskName string) (bool, error) {
	for _, line := range bytes.Split(output, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Task string `json:"task"`
			Data struct {
				Status string `json:"status"`
			} `json:"data"`
		}
		if err := json.Unmarshal(line, &ev); err != nil {
			return false, fmt.Errorf("decode zuru output event: %w", err)
		}
		if ev.Type == "task.end" && ev.Task == taskName && ev.Data.Status == "ok" {
			return true, nil
		}
	}
	return false, nil
}

type cwdResult struct {
	initialIsRoot     bool
	changedToWorker   bool
	persistsAfterCall bool
	newSessionResets  bool
}

func measureVirtualCWD() (cwdResult, error) {
	var out cwdResult
	dir, err := os.MkdirTemp("", "minigo-virtual-cwd-")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(dir)
	if err := os.Mkdir(filepath.Join(dir, "worker"), 0755); err != nil {
		return out, err
	}
	script := filepath.Join(dir, "main.go")
	if err := os.WriteFile(script, []byte(cwdScript), 0644); err != nil {
		return out, err
	}
	e := minigo.NewEngine(dir, minigo.WithWorkingDir(dir))
	ctx := context.Background()
	initial, err := e.RunFile(ctx, script, "Getwd")
	if err != nil {
		return out, fmt.Errorf("initial Getwd: %w", err)
	}
	changed, err := e.RunFile(ctx, script, "ChdirAndGetwd", "worker")
	if err != nil {
		return out, fmt.Errorf("ChdirAndGetwd: %w", err)
	}
	after, err := e.RunFile(ctx, script, "Getwd")
	if err != nil {
		return out, fmt.Errorf("Getwd after ChdirAndGetwd: %w", err)
	}
	sessionValue, err := e.NewSession().RunFile(ctx, script, "Getwd")
	if err != nil {
		return out, fmt.Errorf("Getwd in new session: %w", err)
	}
	worker := filepath.Join(dir, "worker")
	out.initialIsRoot = initial == dir
	out.changedToWorker = changed == worker
	out.persistsAfterCall = after == worker
	out.newSessionResets = sessionValue == dir
	return out, nil
}

type parallelCWDResult struct {
	sameA                  string
	sameB                  string
	sameParentCWDUnchanged bool
	forkedA                string
	forkedB                string
	forkedParentCWDStable  bool
}

func (r parallelCWDResult) sameReadsOwn() bool {
	return r.sameA == "a" && r.sameB == "b"
}

func (r parallelCWDResult) forkedReadsOwn() bool {
	return r.forkedA == "a" && r.forkedB == "b"
}

func measureParallelCWD() (parallelCWDResult, error) {
	var out parallelCWDResult
	dir, err := os.MkdirTemp("", "minigo-parallel-cwd-")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(dir)
	dirA := filepath.Join(dir, "worker-a")
	dirB := filepath.Join(dir, "worker-b")
	for _, spec := range []struct {
		dir     string
		content string
	}{
		{dirA, "a"},
		{dirB, "b"},
	} {
		if err := os.Mkdir(spec.dir, 0755); err != nil {
			return out, err
		}
		if err := os.WriteFile(filepath.Join(spec.dir, "shared.txt"), []byte(spec.content), 0644); err != nil {
			return out, err
		}
	}
	script := filepath.Join(dir, "main.go")
	if err := os.WriteFile(script, []byte(parallelCWDScript), 0644); err != nil {
		return out, err
	}
	ctx := context.Background()

	same := minigo.NewEngine(dir, minigo.WithWorkingDir(dir))
	initialSameCWD, err := same.RunFile(ctx, script, "Getwd")
	if err != nil {
		return out, fmt.Errorf("same-session initial Getwd: %w", err)
	}
	joined, err := same.RunFile(ctx, script, "ParallelRead", dirA, dirB)
	if err != nil {
		return out, fmt.Errorf("same-session ParallelRead: %w", err)
	}
	joinedText, _ := joined.(string)
	for _, part := range strings.Split(joinedText, "|") {
		label, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		switch label {
		case "A":
			out.sameA = value
		case "B":
			out.sameB = value
		}
	}
	finalSameCWD, err := same.RunFile(ctx, script, "Getwd")
	if err != nil {
		return out, fmt.Errorf("same-session final Getwd: %w", err)
	}
	out.sameParentCWDUnchanged = initialSameCWD == finalSameCWD

	parent := minigo.NewEngine(dir, minigo.WithWorkingDir(dir))
	sessionA := parent.NewSession()
	sessionB := parent.NewSession()
	initialParentCWD := parent.WorkingDir()
	var wg sync.WaitGroup
	wg.Add(2)
	var errA, errB error
	go func() {
		defer wg.Done()
		var value any
		value, errA = sessionA.RunFile(ctx, script, "ChdirRead", dirA)
		out.forkedA, _ = value.(string)
	}()
	go func() {
		defer wg.Done()
		var value any
		value, errB = sessionB.RunFile(ctx, script, "ChdirRead", dirB)
		out.forkedB, _ = value.(string)
	}()
	wg.Wait()
	if errA != nil {
		return out, fmt.Errorf("forked session A ChdirRead: %w", errA)
	}
	if errB != nil {
		return out, fmt.Errorf("forked session B ChdirRead: %w", errB)
	}
	out.forkedParentCWDStable = parent.WorkingDir() == initialParentCWD
	return out, nil
}
