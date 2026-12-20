package main

import (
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
