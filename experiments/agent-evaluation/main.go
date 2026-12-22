package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

type evalCase struct {
	ID            string  `json:"id"`
	Matrix        string  `json:"matrix"`
	Title         string  `json:"title"`
	Prompt        string  `json:"prompt"`
	Checks        []check `json:"checks"`
	Setup         []check `json:"setup"`
	SolutionSteps []check `json:"solution_steps"`
	caseDir       string
}

type check struct {
	Name           string   `json:"name"`
	Argv           []string `json:"argv"`
	Exit           int      `json:"exit"`
	StdoutContains []string `json:"stdout_contains"`
}

type checkResult struct {
	Name       string `json:"name"`
	Pass       bool   `json:"pass"`
	Exit       int    `json:"exit"`
	Message    string `json:"message,omitempty"`
	Output     string `json:"-"`
	StartError string `json:"-"`
}

type caseResult struct {
	ID        string        `json:"id"`
	Matrix    string        `json:"matrix"`
	Pass      bool          `json:"pass"`
	Setup     []checkResult `json:"setup,omitempty"`
	Solution  []checkResult `json:"solution_steps,omitempty"`
	Checks    []checkResult `json:"checks"`
	Workspace string        `json:"workspace,omitempty"`
}

func loadCases(root string) ([]evalCase, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var cases []evalCase
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		b, err := os.ReadFile(filepath.Join(dir, "case.json"))
		if err != nil {
			return nil, err
		}
		var c evalCase
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", dir, err)
		}
		if c.ID == "" || c.Matrix == "" || c.Prompt == "" || len(c.Checks) == 0 {
			return nil, fmt.Errorf("%s: id, matrix, prompt, and checks are required", dir)
		}
		c.caseDir = dir
		cases = append(cases, c)
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].ID < cases[j].ID })
	return cases, nil
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		return os.WriteFile(target, b, info.Mode())
	})
}

func prepareWorkspace(c evalCase, parent string) (string, error) {
	workspace := filepath.Join(parent, c.ID)
	if err := os.RemoveAll(workspace); err != nil {
		return "", err
	}
	if err := os.MkdirAll(workspace, 0755); err != nil {
		return "", err
	}
	if err := copyDir(filepath.Join(c.caseDir, "workspace"), workspace); err != nil {
		return "", err
	}
	return workspace, nil
}

func runCheck(zuruBin, workspace string, chk check) checkResult {
	if len(chk.Argv) == 0 {
		return checkResult{Name: chk.Name, Message: "empty argv"}
	}
	argv := append([]string(nil), chk.Argv...)
	for i := range argv {
		argv[i] = strings.ReplaceAll(argv[i], "{zuru}", zuruBin)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = workspace
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	exit := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exit = exitErr.ExitCode()
		} else {
			return checkResult{Name: chk.Name, Message: err.Error(), StartError: err.Error()}
		}
	}
	res := checkResult{Name: chk.Name, Exit: exit, Pass: true, Output: out.String()}
	if exit != chk.Exit {
		res.Pass = false
		res.Message = fmt.Sprintf("exit=%d want=%d output=%s", exit, chk.Exit, out.String())
		return res
	}
	for _, want := range chk.StdoutContains {
		if !strings.Contains(out.String(), want) {
			res.Pass = false
			res.Message = fmt.Sprintf("output lacks %q: %s", want, out.String())
			return res
		}
	}
	return res
}

func runSteps(zuruBin, workspace string, steps []check) ([]checkResult, bool) {
	out := make([]checkResult, 0, len(steps))
	pass := true
	for _, step := range steps {
		res := runCheck(zuruBin, workspace, step)
		out = append(out, res)
		if !res.Pass {
			pass = false
		}
	}
	return out, pass
}

func validateCase(zuruBin string, c evalCase, parent string, solution bool) caseResult {
	workspace, err := prepareWorkspace(c, parent)
	res := caseResult{ID: c.ID, Matrix: c.Matrix, Pass: true, Workspace: workspace}
	if err != nil {
		res.Pass = false
		res.Checks = []checkResult{{Name: "prepare", Message: err.Error()}}
		return res
	}
	var pass bool
	res.Setup, pass = runSteps(zuruBin, workspace, c.Setup)
	if !pass {
		res.Pass = false
	}
	if solution {
		if err := copyDir(filepath.Join(c.caseDir, "solution"), workspace); err != nil {
			res.Pass = false
			res.Checks = []checkResult{{Name: "prepare-solution", Message: err.Error()}}
			return res
		}
		res.Solution, pass = runSteps(zuruBin, workspace, c.SolutionSteps)
		if !pass {
			res.Pass = false
		}
	}
	for _, chk := range c.Checks {
		cr := runCheck(zuruBin, workspace, chk)
		res.Checks = append(res.Checks, cr)
		if !cr.Pass {
			res.Pass = false
		}
	}
	return res
}

func validateSolutions(zuruBin string, cases []evalCase, parent string) []caseResult {
	out := make([]caseResult, 0, len(cases))
	for _, c := range cases {
		out = append(out, validateCase(zuruBin, c, parent, true))
	}
	return out
}

func main() {
	var zuruBin, casesDir, only, outPath, workDir, agentCommand, condition, model, adapterRevision string
	var episodes int
	flag.StringVar(&zuruBin, "zuru", "", "zuru binary path")
	flag.StringVar(&casesDir, "cases", "cases", "case directory")
	flag.StringVar(&only, "case", "", "optional case id")
	flag.StringVar(&outPath, "out", "", "write JSON results to path")
	flag.StringVar(&workDir, "work", "", "keep workspaces under path instead of a temporary directory")
	flag.StringVar(&agentCommand, "agent", "", "run agent measurement with adapter command")
	flag.StringVar(&condition, "condition", "run-store", "measurement condition name")
	flag.StringVar(&model, "model", "", "model label recorded in agent measurement rows")
	flag.IntVar(&episodes, "episodes", 3, "episodes per case in agent measurement")
	flag.StringVar(&adapterRevision, "adapter-revision", "", "adapter revision recorded in agent measurement rows")
	flag.Parse()
	if zuruBin == "" {
		fmt.Fprintln(os.Stderr, "-zuru is required")
		os.Exit(2)
	}
	zuruBin, err := filepath.Abs(zuruBin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	cases, err := loadCases(casesDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if only != "" {
		filtered := cases[:0]
		for _, c := range cases {
			if c.ID == only {
				filtered = append(filtered, c)
			}
		}
		cases = filtered
		if len(cases) == 0 {
			fmt.Fprintf(os.Stderr, "case %q not found\n", only)
			os.Exit(2)
		}
	}
	cleanup := func() {}
	if workDir == "" {
		var err error
		workDir, err = os.MkdirTemp("", "zuru-agent-evaluation-")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		cleanup = func() { _ = os.RemoveAll(workDir) }
	} else {
		workDir, err = filepath.Abs(workDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if err := os.MkdirAll(workDir, 0755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	defer cleanup()
	var results any
	failed := false
	if agentCommand != "" {
		if model == "" {
			fmt.Fprintln(os.Stderr, "-model is required with -agent")
			os.Exit(2)
		}
		if condition == "" {
			fmt.Fprintln(os.Stderr, "-condition must not be empty")
			os.Exit(2)
		}
		if episodes < 1 {
			fmt.Fprintln(os.Stderr, "-episodes must be positive")
			os.Exit(2)
		}
		config := agentEvaluationConfig{
			Condition:       condition,
			Model:           model,
			Episodes:        episodes,
			AdapterRevision: adapterRevision,
			ZuruRevision:    detectZuruRevision(zuruBin),
			CaseSetRevision: detectCaseSetRevision(casesDir),
		}
		rows := evaluateAgentEpisodes(context.Background(), processAgentAdapter{command: agentCommand}, zuruBin, cases, workDir, config)
		results = rows
		for _, row := range rows {
			if !row.Success {
				failed = true
			}
		}
	} else {
		rows := validateSolutions(zuruBin, cases, workDir)
		results = rows
		for _, result := range rows {
			if !result.Pass {
				failed = true
			}
		}
	}
	encoded, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if outPath != "" {
		if err := os.WriteFile(outPath, append(encoded, '\n'), 0644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	} else {
		fmt.Println(string(encoded))
	}
	if failed {
		os.Exit(1)
	}
}
