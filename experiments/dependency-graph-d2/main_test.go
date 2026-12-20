package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestD2QuoteEscapesVariableReferences(t *testing.T) {
	got := d2Quote(`Compile("${VERSION}")`)
	want := `"Compile(\"\${VERSION}\")"`
	if got != want {
		t.Fatalf("d2Quote() = %q, want %q", got, want)
	}
}

func TestParseGraphRejectsLegacyDependencyEvents(t *testing.T) {
	raw := []byte(`{"type":"task.start","span_id":"s1","data":{"name":"Default","args":[],"origin":"explicit"}}
{"type":"dep.edge","parent_span_id":"s1","data":{"parent_task":"Default","dependency_task":"Build","mode":"parallel","key":"k1"}}
`)
	_, err := parseGraph(raw)
	if err == nil || !strings.Contains(err.Error(), "dep.edge is missing args") {
		t.Fatalf("parseGraph error = %v, want missing dep.edge args", err)
	}
}

func TestParseGraphRejectsDependencyStartWithoutKey(t *testing.T) {
	raw := []byte(`{"type":"task.start","span_id":"s1","data":{"name":"Default","args":[],"origin":"explicit"}}
{"type":"dep.edge","parent_span_id":"s1","data":{"parent_task":"Default","dependency_task":"Build","mode":"parallel","key":"k1","args":[]}}
{"type":"task.start","span_id":"s2","parent_span_id":"s1","data":{"name":"Build","args":[],"origin":"dependency"}}
`)
	_, err := parseGraph(raw)
	if err == nil || !strings.Contains(err.Error(), "dependency task.start is missing key") {
		t.Fatalf("parseGraph error = %v, want missing dependency key", err)
	}
}

func TestParseGraphConnectsNestedDependenciesByKey(t *testing.T) {
	raw := []byte(`{"type":"task.start","span_id":"s1","data":{"name":"Default","args":[],"origin":"explicit"}}
{"type":"dep.edge","parent_span_id":"s1","data":{"parent_task":"Default","dependency_task":"Build","mode":"parallel","key":"k1","args":[]}}
{"type":"task.start","span_id":"s2","parent_span_id":"s1","data":{"name":"Build","args":[],"origin":"dependency","key":"k1"}}
{"type":"dep.edge","parent_span_id":"s2","data":{"parent_task":"Build","dependency_task":"Generate","mode":"parallel","key":"k2","args":[]}}
{"type":"task.start","span_id":"s3","parent_span_id":"s2","data":{"name":"Generate","args":[],"origin":"dependency","key":"k2"}}
`)
	g, err := parseGraph(raw)
	if err != nil {
		t.Fatalf("parseGraph: %v", err)
	}
	if len(g.Nodes) != 3 || len(g.Edges) != 2 {
		t.Fatalf("nodes/edges = %d/%d, want 3/2", len(g.Nodes), len(g.Edges))
	}
}

func TestParseGraphConnectsNestedZuruSubprocess(t *testing.T) {
	childLines := []string{
		`{"type":"task.start","run_id":"child","span_id":"c1","data":{"name":"WorkerDefault","args":[],"origin":"explicit"}}`,
		`{"type":"dep.edge","run_id":"child","parent_span_id":"c1","data":{"parent_task":"WorkerDefault","dependency_task":"WorkerBuild","mode":"parallel","key":"shared","args":[]}}`,
		`{"type":"task.start","run_id":"child","span_id":"c2","parent_span_id":"c1","data":{"name":"WorkerBuild","args":[],"origin":"dependency","key":"shared"}}`,
	}
	var raw strings.Builder
	raw.WriteString(`{"type":"task.start","run_id":"parent","span_id":"p1","data":{"name":"Default","args":[],"origin":"explicit"}}` + "\n")
	raw.WriteString(`{"type":"dep.edge","run_id":"parent","parent_span_id":"p1","data":{"parent_task":"Default","dependency_task":"ParentDep","mode":"parallel","key":"shared","args":[]}}` + "\n")
	raw.WriteString(`{"type":"task.start","run_id":"parent","span_id":"p2","parent_span_id":"p1","data":{"name":"ParentDep","args":[],"origin":"dependency","key":"shared"}}` + "\n")
	raw.WriteString(`{"type":"cmd.start","run_id":"parent","span_id":"cmd1","parent_span_id":"p1","data":{"argv":["zuru","run","--dry-run","-f","worker/Taskfile.go","WorkerDefault"],"dir":"."}}` + "\n")
	for _, line := range childLines {
		text, _ := json.Marshal(line)
		fmt.Fprintf(&raw, `{"type":"cmd.stdout","run_id":"parent","span_id":"cmd1","parent_span_id":"p1","data":{"stream":"stdout","text":%s}}`+"\n", text)
	}
	g, err := parseGraph([]byte(raw.String()))
	if err != nil {
		t.Fatalf("parseGraph: %v", err)
	}
	if len(g.Children) != 1 {
		t.Fatalf("child count = %d, want 1", len(g.Children))
	}
	child := g.Children[0]
	if child.Label != "worker/Taskfile.go" {
		t.Fatalf("child label = %q", child.Label)
	}
	if len(child.Graph.Nodes) != 2 || len(child.Graph.Edges) != 1 {
		t.Fatalf("child nodes/edges = %d/%d, want 2/1", len(child.Graph.Nodes), len(child.Graph.Edges))
	}
	if len(g.Nodes) != 3 {
		t.Fatalf("parent nodes = %d, want 3; run-scoped keys must not merge parent and child dependency nodes", len(g.Nodes))
	}
	var spawnEdges, runEdges int
	for _, e := range g.Edges {
		switch e.Mode {
		case "spawns":
			spawnEdges++
		case "zuru run":
			runEdges++
		}
	}
	if spawnEdges != 1 || runEdges != 1 {
		t.Fatalf("boundary edges spawns/run = %d/%d, want 1/1", spawnEdges, runEdges)
	}
	rendered := renderD2(g)
	if !strings.Contains(rendered, `run1: "worker/Taskfile.go"`) {
		t.Fatalf("renderD2 missing child container:\n%s", rendered)
	}
	if !strings.Contains(rendered, `: "zuru run"`) {
		t.Fatalf("renderD2 missing subprocess boundary edge:\n%s", rendered)
	}
}

func TestParseGraphKeepsNestedZuruCommandWithoutExplicitTasks(t *testing.T) {
	childLines := []string{
		`{"type":"run.start","run_id":"child","data":{"command":"run"}}`,
		`{"type":"error","run_id":"child","data":{"kind":"load","message":"missing Taskfile"}}`,
		`{"type":"run.end","run_id":"child","data":{"status":"error","exit_code":1}}`,
	}
	var raw strings.Builder
	raw.WriteString(`{"type":"task.start","run_id":"parent","span_id":"p1","data":{"name":"Default","args":[],"origin":"explicit"}}` + "\n")
	raw.WriteString(`{"type":"cmd.start","run_id":"parent","span_id":"cmd1","parent_span_id":"p1","data":{"argv":["zuru","run","-f","missing/Taskfile.go","Build"],"dir":"."}}` + "\n")
	for _, line := range childLines {
		text, _ := json.Marshal(line)
		fmt.Fprintf(&raw, `{"type":"cmd.stdout","run_id":"parent","span_id":"cmd1","parent_span_id":"p1","data":{"stream":"stdout","text":%s}}`+"\n", text)
	}
	g, err := parseGraph([]byte(raw.String()))
	if err != nil {
		t.Fatalf("parseGraph: %v", err)
	}
	if len(g.Children) != 0 {
		t.Fatalf("child count = %d, want 0", len(g.Children))
	}
	if len(g.Nodes) != 2 {
		t.Fatalf("parent nodes = %d, want root task plus subprocess command node", len(g.Nodes))
	}
	var spawnEdges int
	for _, e := range g.Edges {
		if e.Mode == "spawns" {
			spawnEdges++
		}
	}
	if spawnEdges != 1 {
		t.Fatalf("spawn edges = %d, want 1", spawnEdges)
	}
}

func TestParseGraphMarksNestedZuruCommandPlannedInDryRun(t *testing.T) {
	raw := []byte(`{"type":"task.start","run_id":"parent","span_id":"p1","data":{"name":"Default","args":[],"origin":"explicit"}}
{"type":"cmd.start","run_id":"parent","span_id":"cmd1","parent_span_id":"p1","data":{"argv":["zuru","run","-f","worker/Taskfile.go","Build"],"dir":".","dry_run":true}}
`)
	g, err := parseGraph(raw)
	if err != nil {
		t.Fatalf("parseGraph: %v", err)
	}
	if len(g.Nodes) != 2 {
		t.Fatalf("parent nodes = %d, want root task plus planned command node", len(g.Nodes))
	}
	for _, e := range g.Edges {
		if e.Mode == "spawns" {
			t.Fatalf("dry-run command must not use spawns edge: %#v", e)
		}
		if e.Mode == "planned" {
			return
		}
	}
	t.Fatalf("planned edge not found: %#v", g.Edges)
}

func TestParseGraphConnectsGrandchildZuruSubprocess(t *testing.T) {
	grandchildLines := []string{
		`{"type":"task.start","run_id":"grandchild","span_id":"g1","data":{"name":"GrandDefault","args":[],"origin":"explicit"}}`,
	}
	childLines := []string{
		`{"type":"task.start","run_id":"child","span_id":"c1","data":{"name":"WorkerDefault","args":[],"origin":"explicit"}}`,
		`{"type":"dep.edge","run_id":"child","parent_span_id":"c1","data":{"parent_task":"WorkerDefault","dependency_task":"WorkerBuild","mode":"parallel","key":"ck1","args":[]}}`,
		`{"type":"task.start","run_id":"child","span_id":"c2","parent_span_id":"c1","data":{"name":"WorkerBuild","args":[],"origin":"dependency","key":"ck1"}}`,
		`{"type":"cmd.start","run_id":"child","span_id":"ccmd1","parent_span_id":"c2","data":{"argv":["zuru","run","--dry-run","-f","grandchild/Taskfile.go","GrandDefault"],"dir":"worker"}}`,
	}
	for _, line := range grandchildLines {
		text, _ := json.Marshal(line)
		childLines = append(childLines, fmt.Sprintf(`{"type":"cmd.stdout","run_id":"child","span_id":"ccmd1","parent_span_id":"c2","data":{"stream":"stdout","text":%s}}`, text))
	}

	var raw strings.Builder
	raw.WriteString(`{"type":"task.start","run_id":"parent","span_id":"p1","data":{"name":"Default","args":[],"origin":"explicit"}}` + "\n")
	raw.WriteString(`{"type":"cmd.start","run_id":"parent","span_id":"cmd1","parent_span_id":"p1","data":{"argv":["zuru","run","-f","worker/Taskfile.go","WorkerDefault"],"dir":"."}}` + "\n")
	for _, line := range childLines {
		text, _ := json.Marshal(line)
		fmt.Fprintf(&raw, `{"type":"cmd.stdout","run_id":"parent","span_id":"cmd1","parent_span_id":"p1","data":{"stream":"stdout","text":%s}}`+"\n", text)
	}

	g, err := parseGraph([]byte(raw.String()))
	if err != nil {
		t.Fatalf("parseGraph: %v", err)
	}
	if len(g.Children) != 1 {
		t.Fatalf("child count = %d, want 1", len(g.Children))
	}
	child := g.Children[0]
	if len(child.Graph.Children) != 1 {
		t.Fatalf("grandchild count = %d, want 1", len(child.Graph.Children))
	}
	grandchild := child.Graph.Children[0]
	if grandchild.Label != "worker/grandchild/Taskfile.go" {
		t.Fatalf("grandchild label = %q", grandchild.Label)
	}
	rendered := renderD2(g)
	if !strings.Contains(rendered, `run1.run2: "worker/grandchild/Taskfile.go"`) {
		t.Fatalf("renderD2 missing nested grandchild container:\n%s", rendered)
	}
}
