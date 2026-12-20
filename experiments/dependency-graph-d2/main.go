package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type event struct {
	Type         string         `json:"type"`
	RunID        string         `json:"run_id"`
	SpanID       string         `json:"span_id"`
	ParentSpanID string         `json:"parent_span_id"`
	Task         string         `json:"task"`
	Data         map[string]any `json:"data"`
}

type node struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Origin string `json:"origin,omitempty"`
	Status string `json:"status,omitempty"`
}

type edge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Mode  string `json:"mode"`
	Count int    `json:"count"`
}

type graph struct {
	Nodes        map[string]*node  `json:"-"`
	Edges        map[string]*edge  `json:"-"`
	SpanNodes    map[string]string `json:"-"`
	ExplicitKeys []string          `json:"-"`
	Children     []*childRun       `json:"-"`
}

type childRun struct {
	Label        string
	CommandKey   string
	CommandLabel string
	Graph        *graph
}

type summary struct {
	OutputDir string         `json:"output_dir"`
	Events    string         `json:"events"`
	D2        string         `json:"d2"`
	D2CLI     string         `json:"d2_cli,omitempty"`
	Rendered  []render       `json:"rendered,omitempty"`
	Nodes     []node         `json:"nodes"`
	Edges     []edge         `json:"edges"`
	ChildRuns []childSummary `json:"child_runs,omitempty"`
}

type childSummary struct {
	Label    string `json:"label"`
	Command  string `json:"command"`
	Nodes    int    `json:"nodes"`
	Edges    int    `json:"edges"`
	Children int    `json:"children"`
}

type render struct {
	Layout string `json:"layout"`
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	var outDir string
	var eventsPath string
	var d2Path string
	flag.StringVar(&outDir, "out", "", "output directory (default: temporary directory)")
	flag.StringVar(&eventsPath, "events", "", "read zuru JSONL events from this file instead of running the fixture; use - for stdin")
	flag.StringVar(&d2Path, "d2", "", "d2 CLI path (default: D2 env or PATH)")
	flag.Parse()

	if outDir == "" {
		dir, err := os.MkdirTemp("", "zuru-dependency-graph-d2-*")
		if err != nil {
			return err
		}
		outDir = dir
	} else {
		if err := os.MkdirAll(outDir, 0755); err != nil {
			return err
		}
	}
	outDir, err := filepath.Abs(outDir)
	if err != nil {
		return err
	}

	var raw []byte
	if eventsPath != "" {
		raw, err = readEvents(eventsPath)
	} else {
		raw, err = runFixture(outDir)
	}
	if err != nil {
		return err
	}
	g, err := parseGraph(raw)
	if err != nil {
		return err
	}
	eventsFile := filepath.Join(outDir, "events.jsonl")
	if err := os.WriteFile(eventsFile, raw, 0600); err != nil {
		return err
	}
	source := renderD2(g)
	d2File := filepath.Join(outDir, "graph.d2")
	if err := os.WriteFile(d2File, []byte(source), 0644); err != nil {
		return err
	}

	cli := findD2(d2Path)
	out := summary{OutputDir: outDir, Events: eventsFile, D2: d2File, D2CLI: cli, Nodes: sortedNodes(g), Edges: sortedEdges(g), ChildRuns: childSummaries(g)}
	if cli != "" {
		for _, layout := range []string{"tala", "elk", "dagre"} {
			r, err := renderSVG(cli, layout, d2File, outDir)
			if err != nil {
				return fmt.Errorf("render %s: %w", layout, err)
			}
			out.Rendered = append(out.Rendered, r)
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func readEvents(path string) ([]byte, error) {
	if path == "-" {
		var buf bytes.Buffer
		_, err := buf.ReadFrom(os.Stdin)
		return buf.Bytes(), err
	}
	return os.ReadFile(path)
}

func runFixture(outDir string) ([]byte, error) {
	repo, err := filepath.Abs("../..")
	if err != nil {
		return nil, err
	}
	binDir, err := os.MkdirTemp("", "zuru-dependency-graph-bin-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(binDir)
	bin := filepath.Join(binDir, "zuru")
	build := exec.Command("go", "build", "-o", bin, "./cmd/zuru")
	build.Dir = repo
	if out, err := build.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("build zuru: %w\n%s", err, out)
	}

	fixture := filepath.Join(outDir, "fixture")
	if err := os.MkdirAll(fixture, 0755); err != nil {
		return nil, err
	}
	files := map[string]string{
		"go.mod": "module fixture.test/dependency-graph-d2\n\ngo 1.27.0\n",
		"Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// Default is the explicit root task.
func Default() error {
	task.Deps(Build, Test)
	return task.Run("zuru", "run", "--dry-run", "-f", "worker/Taskfile.go", "WorkerDefault")
}

// Build composes nested parallel dependencies.
func Build() error {
	task.Deps(task.F(Compile, "linux"), Assets)
	return nil
}

// Test composes nested serial dependencies.
func Test() error {
	task.SerialDeps(task.F(Compile, "linux"), task.F(Compile, "darwin"))
	return nil
}

// Compile is a parameterized shared dependency.
func Compile(target string) error {
	task.Deps(Generate)
	return nil
}

// Assets shares the code generation dependency.
func Assets() error {
	task.Deps(Generate)
	return nil
}

// Generate is the shared leaf task.
func Generate() error {
	return nil
}
`,
		"worker/Taskfile.go": `//go:build task

package main

import "github.com/podhmo/zuru/task"

// WorkerDefault is the explicit root in the child taskfile.
func WorkerDefault() error {
	task.Deps(WorkerBuild)
	return nil
}

// WorkerBuild is a nested dependency in the child taskfile.
func WorkerBuild() error {
	task.Deps(task.F(WorkerCompile, "worker"))
	return nil
}

// WorkerCompile is a parameterized child dependency.
func WorkerCompile(target string) error {
	task.Deps(WorkerGenerate)
	return nil
}

// WorkerGenerate is the child leaf task.
func WorkerGenerate() error {
	return nil
}
`,
	}
	for name, src := range files {
		path := filepath.Join(fixture, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte(src), 0644); err != nil {
			return nil, err
		}
	}
	env := append(os.Environ(), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	taskfile := filepath.Join(fixture, "Taskfile.go")
	traceFile := filepath.Join(outDir, "command-trace.jsonl")

	record := exec.Command(bin, "run", "--record-commands", traceFile, "-f", taskfile)
	record.Env = env
	var recordStdout, recordStderr bytes.Buffer
	record.Stdout = &recordStdout
	record.Stderr = &recordStderr
	if err := record.Run(); err != nil {
		return nil, fmt.Errorf("zuru run record: %w\nstderr:\n%s\nstdout:\n%s", err, recordStderr.String(), recordStdout.String())
	}
	if err := os.Chmod(traceFile, 0600); err != nil {
		return nil, fmt.Errorf("protect command trace: %w", err)
	}

	replay := exec.Command(bin, "run", "--replay-commands", traceFile, "-f", taskfile)
	replay.Env = env
	var stdout, stderr bytes.Buffer
	replay.Stdout = &stdout
	replay.Stderr = &stderr
	if err := replay.Run(); err != nil {
		return nil, fmt.Errorf("zuru run replay: %w\nstderr:\n%s\nstdout:\n%s", err, stderr.String(), stdout.String())
	}
	return stdout.Bytes(), nil
}

func parseGraph(raw []byte) (*graph, error) {
	return parseGraphDepth(raw, 0)
}

func parseGraphDepth(raw []byte, depth int) (*graph, error) {
	if depth >= 8 {
		return nil, fmt.Errorf("nested zuru graph depth exceeds 8")
	}
	g := &graph{Nodes: map[string]*node{}, Edges: map[string]*edge{}, SpanNodes: map[string]string{}}
	var events []event
	for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev event
		if err := json.Unmarshal(line, &ev); err != nil {
			return nil, fmt.Errorf("decode event %q: %w", line, err)
		}
		events = append(events, ev)
	}
	if err := validateGraphMetadata(events); err != nil {
		return nil, err
	}
	for _, ev := range events {
		if ev.Type != "task.start" {
			continue
		}
		name, _ := ev.Data["name"].(string)
		key := spanNodeKey(ev)
		g.SpanNodes[ev.SpanID] = key
		origin, _ := ev.Data["origin"].(string)
		ensureNode(g, key, name, ev.Data["args"]).Origin = origin
		if origin == "explicit" {
			g.ExplicitKeys = append(g.ExplicitKeys, key)
		}
	}
	for _, ev := range events {
		if ev.Type != "task.end" {
			continue
		}
		key := g.SpanNodes[ev.SpanID]
		if key == "" {
			continue
		}
		if n := g.Nodes[key]; n != nil {
			n.Status, _ = ev.Data["status"].(string)
		}
	}
	for _, ev := range events {
		if ev.Type != "dep.edge" {
			continue
		}
		parentTask, _ := ev.Data["parent_task"].(string)
		dependencyTask, _ := ev.Data["dependency_task"].(string)
		from := g.SpanNodes[ev.ParentSpanID]
		if from == "" {
			from = nodeKey(ev.RunID, parentTask, nil)
			ensureNode(g, from, parentTask, nil)
		}
		to := dependencyNodeKey(ev.RunID, ev.Data["key"], dependencyTask, ev.Data["args"])
		ensureNode(g, to, dependencyTask, ev.Data["args"])
		mode, _ := ev.Data["mode"].(string)
		addEdge(g, from, to, mode)
	}
	if err := attachChildRuns(g, events, depth); err != nil {
		return nil, err
	}
	return g, nil
}

type nestedZuruCommand struct {
	runID        string
	spanID       string
	parentSpanID string
	argv         []string
	dir          string
	dryRun       bool
	stdout       []string
}

func attachChildRuns(g *graph, events []event, depth int) error {
	commands := map[string]*nestedZuruCommand{}
	var order []string
	for _, ev := range events {
		switch ev.Type {
		case "cmd.start":
			argv := stringListValue(ev.Data["argv"])
			if !isZuruRunCommand(argv) {
				continue
			}
			commands[ev.SpanID] = &nestedZuruCommand{
				runID:        ev.RunID,
				spanID:       ev.SpanID,
				parentSpanID: ev.ParentSpanID,
				argv:         argv,
			}
			if dir, _ := ev.Data["dir"].(string); dir != "" {
				commands[ev.SpanID].dir = dir
			}
			commands[ev.SpanID].dryRun, _ = ev.Data["dry_run"].(bool)
			order = append(order, ev.SpanID)
		case "cmd.stdout":
			cmd := commands[ev.SpanID]
			if cmd == nil {
				continue
			}
			text, _ := ev.Data["text"].(string)
			cmd.stdout = append(cmd.stdout, text)
		}
	}
	for _, spanID := range order {
		cmd := commands[spanID]
		commandLabel := shellJoin(cmd.argv)
		commandKey := commandNodeKey(cmd.runID, cmd.spanID)
		ensureNode(g, commandKey, commandLabel, nil).Origin = "subprocess"
		parent := g.SpanNodes[cmd.parentSpanID]
		if parent != "" {
			mode := "spawns"
			if cmd.dryRun {
				mode = "planned"
			}
			addEdge(g, parent, commandKey, mode)
		}
		if len(cmd.stdout) == 0 {
			continue
		}
		raw := []byte(strings.Join(cmd.stdout, "\n") + "\n")
		child, err := parseGraphDepth(raw, depth+1)
		if err != nil {
			return fmt.Errorf("decode nested zuru output for %s: %w", strings.Join(cmd.argv, " "), err)
		}
		if len(child.ExplicitKeys) == 0 {
			continue
		}
		for _, root := range child.ExplicitKeys {
			addEdge(g, commandKey, root, "zuru run")
		}
		g.Children = append(g.Children, &childRun{
			Label:        zuruTaskfileLabel(cmd.argv, cmd.dir),
			CommandKey:   commandKey,
			CommandLabel: commandLabel,
			Graph:        child,
		})
	}
	return nil
}

func addEdge(g *graph, from, to, mode string) {
	edgeKey := from + "\x00" + to + "\x00" + mode
	if e := g.Edges[edgeKey]; e != nil {
		e.Count++
	} else {
		g.Edges[edgeKey] = &edge{From: from, To: to, Mode: mode, Count: 1}
	}
}

func stringListValue(raw any) []string {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func isZuruRunCommand(argv []string) bool {
	return len(argv) >= 2 && filepath.Base(argv[0]) == "zuru" && argv[1] == "run"
}

func zuruTaskfileLabel(argv []string, dir string) string {
	file := "Taskfile.go"
	for i := 2; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "-f":
			if i+1 < len(argv) {
				file = argv[i+1]
				i++
			}
		case strings.HasPrefix(a, "-f="):
			file = strings.TrimPrefix(a, "-f=")
		}
	}
	if dir != "" && dir != "." && !filepath.IsAbs(file) {
		return filepath.Join(dir, file)
	}
	return file
}

func shellJoin(argv []string) string {
	parts := make([]string, len(argv))
	for i, arg := range argv {
		if arg == "" || strings.ContainsAny(arg, " \t\n\"'\\") {
			parts[i] = strconv.Quote(arg)
		} else {
			parts[i] = arg
		}
	}
	return strings.Join(parts, " ")
}

func commandNodeKey(runID, spanID string) string {
	return runID + "\x00cmd\x00" + spanID
}

func validateGraphMetadata(events []event) error {
	for _, ev := range events {
		switch ev.Type {
		case "dep.edge":
			if _, ok := ev.Data["args"]; !ok {
				return fmt.Errorf("dep.edge is missing args; regenerate events with a zuru binary that includes dependency graph correlation metadata")
			}
			if key, _ := ev.Data["key"].(string); key == "" {
				return fmt.Errorf("dep.edge is missing key; regenerate events with a zuru binary that includes dependency graph correlation metadata")
			}
		case "task.start":
			origin, _ := ev.Data["origin"].(string)
			if origin != "dependency" {
				continue
			}
			if key, _ := ev.Data["key"].(string); key == "" {
				return fmt.Errorf("dependency task.start is missing key; regenerate events with a zuru binary that includes dependency graph correlation metadata")
			}
		}
	}
	return nil
}

func spanNodeKey(ev event) string {
	if key, _ := ev.Data["key"].(string); key != "" {
		return dependencyNodeKey(ev.RunID, key, "", nil)
	}
	return ev.RunID + "\x00span\x00" + ev.SpanID
}

func dependencyNodeKey(runID string, raw any, fallbackName string, fallbackArgs any) string {
	if key, _ := raw.(string); key != "" {
		return runID + "\x00dep\x00" + key
	}
	return nodeKey(runID, fallbackName, fallbackArgs)
}

func ensureNode(g *graph, key, name string, args any) *node {
	if n := g.Nodes[key]; n != nil {
		return n
	}
	n := &node{Key: key, Label: label(name, args)}
	g.Nodes[key] = n
	return n
}

func nodeKey(runID, name string, args any) string {
	b, err := json.Marshal([]any{name, canonicalJSON(args)})
	if err != nil {
		return runID + "\x00semantic\x00" + name
	}
	return runID + "\x00semantic\x00" + string(b)
}

func canonicalJSON(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = canonicalJSON(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = canonicalJSON(item)
		}
		return out
	default:
		return x
	}
}

func label(name string, args any) string {
	items, ok := args.([]any)
	if !ok || len(items) == 0 {
		return name
	}
	parts := make([]string, len(items))
	for i, item := range items {
		switch x := item.(type) {
		case string:
			b, _ := json.Marshal(x)
			parts[i] = string(b)
		default:
			b, _ := json.Marshal(x)
			parts[i] = string(b)
		}
	}
	return name + "(" + strings.Join(parts, ", ") + ")"
}

func edgeNodeLabel(g *graph, key string) string {
	if n := g.Nodes[key]; n != nil {
		return n.Label
	}
	return key
}

func childSummaries(g *graph) []childSummary {
	var out []childSummary
	for _, child := range sortedChildRuns(g) {
		out = append(out, childSummary{
			Label:    child.Label,
			Command:  child.CommandLabel,
			Nodes:    len(child.Graph.Nodes),
			Edges:    len(child.Graph.Edges),
			Children: len(child.Graph.Children),
		})
		out = append(out, childSummaries(child.Graph)...)
	}
	return out
}

func renderD2(g *graph) string {
	ids := map[string]string{}
	var declarations strings.Builder
	nodeCounter := 0
	runCounter := 0
	declareGraph(&declarations, g, "", ids, &nodeCounter, &runCounter)
	labels := map[string]string{}
	collectLabels(g, labels)

	var edgeLines strings.Builder
	writeEdgeLines(&edgeLines, g, ids, labels)

	var b strings.Builder
	b.WriteString("direction: right\n\n")
	b.WriteString(declarations.String())
	b.WriteByte('\n')
	b.WriteString(edgeLines.String())
	return b.String()
}

func declareGraph(out *strings.Builder, g *graph, prefix string, ids map[string]string, nodeCounter, runCounter *int) {
	for _, n := range sortedNodes(g) {
		(*nodeCounter)++
		localID := fmt.Sprintf("n%d", *nodeCounter)
		id := joinD2Path(prefix, localID)
		ids[n.Key] = id
		fmt.Fprintf(out, "%s: %s\n", id, d2Quote(n.Label))
	}
	for _, child := range sortedChildRuns(g) {
		(*runCounter)++
		localID := fmt.Sprintf("run%d", *runCounter)
		id := joinD2Path(prefix, localID)
		fmt.Fprintf(out, "%s: %s\n", id, d2Quote(child.Label))
		declareGraph(out, child.Graph, id, ids, nodeCounter, runCounter)
	}
}

func joinD2Path(prefix, local string) string {
	if prefix == "" {
		return local
	}
	return prefix + "." + local
}

func sortedChildRuns(g *graph) []*childRun {
	out := append([]*childRun(nil), g.Children...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Label != out[j].Label {
			return out[i].Label < out[j].Label
		}
		if out[i].CommandLabel != out[j].CommandLabel {
			return out[i].CommandLabel < out[j].CommandLabel
		}
		return out[i].CommandKey < out[j].CommandKey
	})
	return out
}

func collectLabels(g *graph, out map[string]string) {
	for key, n := range g.Nodes {
		out[key] = n.Label
	}
	for _, child := range g.Children {
		collectLabels(child.Graph, out)
	}
}

func writeEdgeLines(out *strings.Builder, g *graph, ids map[string]string, labels map[string]string) {
	for _, e := range sortedEdgesWithLabels(g, labels) {
		label := e.Mode
		if e.Count > 1 {
			label = fmt.Sprintf("%s x%d", label, e.Count)
		}
		fmt.Fprintf(out, "%s -> %s: %s\n", ids[e.From], ids[e.To], d2Quote(label))
	}
	for _, child := range sortedChildRuns(g) {
		writeEdgeLines(out, child.Graph, ids, labels)
	}
}

func sortedEdgesWithLabels(g *graph, labels map[string]string) []edge {
	out := make([]edge, 0, len(g.Edges))
	for _, e := range g.Edges {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		fromI, fromJ := labels[out[i].From], labels[out[j].From]
		if fromI != fromJ {
			return fromI < fromJ
		}
		toI, toJ := labels[out[i].To], labels[out[j].To]
		if toI != toJ {
			return toI < toJ
		}
		return out[i].Mode < out[j].Mode
	})
	return out
}

func sortedNodes(g *graph) []node {
	out := make([]node, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		out = append(out, *n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Label == out[j].Label {
			return out[i].Key < out[j].Key
		}
		return out[i].Label < out[j].Label
	})
	return out
}

func sortedEdges(g *graph) []edge {
	out := make([]edge, 0, len(g.Edges))
	for _, e := range g.Edges {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		fromI, fromJ := edgeNodeLabel(g, out[i].From), edgeNodeLabel(g, out[j].From)
		if fromI != fromJ {
			return fromI < fromJ
		}
		toI, toJ := edgeNodeLabel(g, out[i].To), edgeNodeLabel(g, out[j].To)
		if toI != toJ {
			return toI < toJ
		}
		return out[i].Mode < out[j].Mode
	})
	return out
}

func d2Quote(s string) string {
	b, _ := json.Marshal(s)
	return strings.ReplaceAll(string(b), "${", `\${`)
}

func findD2(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if v := os.Getenv("D2"); v != "" {
		return v
	}
	if v, err := exec.LookPath("d2"); err == nil {
		return v
	}
	return ""
}

func renderSVG(cli, layout, input, outDir string) (render, error) {
	output := filepath.Join(outDir, "graph-"+layout+".svg")
	cmd := exec.Command(cli, "--layout", layout, input, output)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return render{}, fmt.Errorf("%w\n%s", err, stderr.String())
	}
	st, err := os.Stat(output)
	if err != nil {
		return render{}, err
	}
	return render{Layout: layout, Path: output, Bytes: st.Size()}, nil
}
