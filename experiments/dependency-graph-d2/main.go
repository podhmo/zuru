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
	"strings"
)

type event struct {
	Type         string         `json:"type"`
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
	Nodes map[string]*node `json:"-"`
	Edges map[string]*edge `json:"-"`
}

type summary struct {
	OutputDir string   `json:"output_dir"`
	Events    string   `json:"events"`
	D2        string   `json:"d2"`
	D2CLI     string   `json:"d2_cli,omitempty"`
	Rendered  []render `json:"rendered,omitempty"`
	Nodes     []node   `json:"nodes"`
	Edges     []edge   `json:"edges"`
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
	eventsFile := filepath.Join(outDir, "events.jsonl")
	if err := os.WriteFile(eventsFile, raw, 0600); err != nil {
		return err
	}

	g, err := parseGraph(raw)
	if err != nil {
		return err
	}
	source := renderD2(g)
	d2File := filepath.Join(outDir, "graph.d2")
	if err := os.WriteFile(d2File, []byte(source), 0644); err != nil {
		return err
	}

	cli := findD2(d2Path)
	out := summary{OutputDir: outDir, Events: eventsFile, D2: d2File, D2CLI: cli, Nodes: sortedNodes(g), Edges: sortedEdges(g)}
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
	return nil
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
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(fixture, name), []byte(src), 0644); err != nil {
			return nil, err
		}
	}
	cmd := exec.Command(bin, "run", "--dry-run", "-f", filepath.Join(fixture, "Taskfile.go"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("zuru run: %w\nstderr:\n%s\nstdout:\n%s", err, stderr.String(), stdout.String())
	}
	return stdout.Bytes(), nil
}

func parseGraph(raw []byte) (*graph, error) {
	g := &graph{Nodes: map[string]*node{}, Edges: map[string]*edge{}}
	spanNodes := map[string]string{}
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
		spanNodes[ev.SpanID] = key
		origin, _ := ev.Data["origin"].(string)
		ensureNode(g, key, name, ev.Data["args"]).Origin = origin
	}
	for _, ev := range events {
		if ev.Type != "task.end" {
			continue
		}
		key := spanNodes[ev.SpanID]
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
		from := spanNodes[ev.ParentSpanID]
		if from == "" {
			from = nodeKey(parentTask, nil)
			ensureNode(g, from, parentTask, nil)
		}
		to := dependencyNodeKey(ev.Data["key"], dependencyTask, ev.Data["args"])
		ensureNode(g, to, dependencyTask, ev.Data["args"])
		mode, _ := ev.Data["mode"].(string)
		edgeKey := from + "\x00" + to + "\x00" + mode
		if e := g.Edges[edgeKey]; e != nil {
			e.Count++
		} else {
			g.Edges[edgeKey] = &edge{From: from, To: to, Mode: mode, Count: 1}
		}
	}
	return g, nil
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
		return dependencyNodeKey(key, "", nil)
	}
	return "span\x00" + ev.SpanID
}

func dependencyNodeKey(raw any, fallbackName string, fallbackArgs any) string {
	if key, _ := raw.(string); key != "" {
		return "dep\x00" + key
	}
	return nodeKey(fallbackName, fallbackArgs)
}

func ensureNode(g *graph, key, name string, args any) *node {
	if n := g.Nodes[key]; n != nil {
		return n
	}
	n := &node{Key: key, Label: label(name, args)}
	g.Nodes[key] = n
	return n
}

func nodeKey(name string, args any) string {
	b, err := json.Marshal([]any{name, canonicalJSON(args)})
	if err != nil {
		return name
	}
	return string(b)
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

func renderD2(g *graph) string {
	nodes := sortedNodes(g)
	edges := sortedEdges(g)
	ids := map[string]string{}
	for i, n := range nodes {
		ids[n.Key] = fmt.Sprintf("n%d", i+1)
	}
	var b strings.Builder
	b.WriteString("direction: right\n\n")
	for _, n := range nodes {
		fmt.Fprintf(&b, "%s: %s\n", ids[n.Key], d2Quote(n.Label))
	}
	b.WriteByte('\n')
	for _, e := range edges {
		label := e.Mode
		if e.Count > 1 {
			label = fmt.Sprintf("%s x%d", label, e.Count)
		}
		fmt.Fprintf(&b, "%s -> %s: %s\n", ids[e.From], ids[e.To], d2Quote(label))
	}
	return b.String()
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
