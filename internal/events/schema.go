package events

import (
	"encoding/json"
	"fmt"

	"github.com/invopop/jsonschema"
)

// TaskParam is the canonical machine-readable description of one task argument.
type TaskParam struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Variadic bool   `json:"variadic,omitempty"`
}

// TaskInfo is the canonical machine-readable description of a discovered task.
type TaskInfo struct {
	Name         string         `json:"name"`
	Params       []TaskParam    `json:"params" jsonschema:"nullable"`
	ParamsSchema map[string]any `json:"params_schema"`
	Doc          string         `json:"doc"`
	File         string         `json:"file"`
}

// TaskParamsSchema returns the JSON Schema accepted by the named params object
// for one task invocation. The positional params list remains authoritative for
// ordering and variadic expansion; params_schema describes named --task-json input.
func TaskParamsSchema(params []TaskParam) map[string]any {
	properties := map[string]any{}
	required := []any{}
	for _, param := range params {
		var schema map[string]any
		switch param.Type {
		case "string":
			schema = map[string]any{"type": "string"}
		case "bool":
			schema = map[string]any{"type": "boolean"}
		case "int":
			schema = map[string]any{"type": "integer"}
		case "[]string":
			schema = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
		default:
			continue
		}
		if param.Variadic {
			schema = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
		} else {
			required = append(required, param.Name)
		}
		properties[param.Name] = schema
	}
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties":           properties,
		"required":             required,
	}
}

// TaskInvocation is the canonical machine-readable invocation in run.start.
type TaskInvocation struct {
	Name       string         `json:"name"`
	Args       []any          `json:"args,omitempty"`
	Params     map[string]any `json:"params,omitempty"`
	HasParams  bool           `json:"-"`
	Positional bool           `json:"-"`
}

type RunStartData struct {
	Command           string           `json:"command"`
	Argv              []string         `json:"argv"`
	CWD               string           `json:"cwd"`
	InvocationCWD     string           `json:"invocation_cwd"`
	Minigo            string           `json:"minigo"`
	Go                string           `json:"go"`
	DryRun            bool             `json:"dry_run"`
	Zuru              string           `json:"zuru"`
	ZuruRevision      string           `json:"zuru_revision,omitempty"`
	ZuruRevisionTime  string           `json:"zuru_revision_time,omitempty"`
	ZuruRevisionDirty bool             `json:"zuru_revision_dirty,omitempty"`
	Files             []string         `json:"files,omitempty"`
	RequestedTasks    []TaskInvocation `json:"requested_tasks,omitempty"`
}

type FailureDigestEntry struct {
	Type       string   `json:"type"`
	SpanID     string   `json:"span_id"`
	StderrTail []string `json:"stderr_tail"`
	Task       string   `json:"task,omitempty"`
}

type RunEndData struct {
	Status               string               `json:"status"`
	ExitCode             int                  `json:"exit_code"`
	DurationMS           int64                `json:"duration_ms"`
	TaskStartedCount     int                  `json:"task_started_count"`
	TaskInfoCount        int                  `json:"task_info_count"`
	CommandCount         int                  `json:"command_count"`
	FailureDigest        []FailureDigestEntry `json:"failure_digest,omitempty"`
	FailureDigestOmitted int                  `json:"failure_digest_omitted,omitempty"`
	RunRecordPath        string               `json:"run_record_path,omitempty"`
	RunRecordIncomplete  bool                 `json:"run_record_incomplete,omitempty"`
}

type ErrorEventData struct {
	Error ErrorObject `json:"error"`
}

type VersionData struct {
	Minigo            string `json:"minigo"`
	Go                string `json:"go"`
	Zuru              string `json:"zuru"`
	ZuruRevision      string `json:"zuru_revision,omitempty"`
	ZuruRevisionTime  string `json:"zuru_revision_time,omitempty"`
	ZuruRevisionDirty bool   `json:"zuru_revision_dirty,omitempty"`
}

type TaskStartData struct {
	Name   string `json:"name"`
	Args   []any  `json:"args"`
	Origin string `json:"origin"`
	Key    string `json:"key,omitempty"`
}

type TaskEndData struct {
	Status     string       `json:"status"`
	DurationMS int64        `json:"duration_ms"`
	Error      *ErrorObject `json:"error,omitempty"`
}

type TaskSkipData struct {
	Name   string `json:"name"`
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

type DepEdgeData struct {
	ParentTask     string `json:"parent_task"`
	DependencyTask string `json:"dependency_task"`
	Mode           string `json:"mode"`
	Key            string `json:"key"`
	Args           []any  `json:"args"`
}

type LoadImport struct {
	Path       string `json:"path"`
	Resolution string `json:"resolution"`
}

type LoadEntryFile struct {
	File            string       `json:"file"`
	DeclaredImports []LoadImport `json:"declared_imports"`
}

type LoadClosureEntry struct {
	Path       string `json:"path"`
	Resolution string `json:"resolution"`
	BestEffort bool   `json:"best_effort"`
}

type LoadEntryData struct {
	Mode                  string             `json:"mode"`
	Files                 []LoadEntryFile    `json:"files"`
	DeclaredImportClosure []LoadClosureEntry `json:"declared_import_closure"`
}

type LoadPackageData struct {
	Operation           string       `json:"operation"`
	RequestedImportPath string       `json:"requested_import_path,omitempty"`
	FromDir             string       `json:"from_dir,omitempty"`
	ResolvedImportPath  string       `json:"resolved_import_path,omitempty"`
	Dir                 string       `json:"dir,omitempty"`
	Files               []string     `json:"files,omitempty"`
	Standard            bool         `json:"standard,omitempty"`
	Origin              string       `json:"origin,omitempty"`
	Error               *ErrorObject `json:"error,omitempty"`
}

type TaskInfoData = TaskInfo

type CommandStartData struct {
	Argv        []string `json:"argv"`
	Dir         string   `json:"dir"`
	Capture     string   `json:"capture"`
	DryRun      bool     `json:"dry_run"`
	CommandMode string   `json:"command_mode"`
}

type CommandEndData struct {
	Status      string       `json:"status"`
	DurationMS  int64        `json:"duration_ms"`
	StdoutBytes int64        `json:"stdout_bytes"`
	StderrBytes int64        `json:"stderr_bytes"`
	ExitCode    *int         `json:"exit_code,omitempty"`
	Error       *ErrorObject `json:"error,omitempty"`
}

type CommandOutputData struct {
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

type ScriptOutputData struct {
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

type LogData struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

type EffectStartData struct {
	Op       string `json:"op"`
	Path     string `json:"path"`
	DryRun   bool   `json:"dry_run"`
	Coverage string `json:"coverage"`
}

type EffectEndData struct {
	Status     string       `json:"status"`
	DurationMS int64        `json:"duration_ms"`
	Coverage   string       `json:"coverage"`
	Error      *ErrorObject `json:"error,omitempty"`
}

type DoctorCheckData struct {
	Check   string `json:"check"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

type InitResultData struct {
	File   string   `json:"file"`
	Status string   `json:"status"`
	Next   []string `json:"next"`
}

type eventTypeSpec struct {
	Type        string
	Description string
	Data        any
}

func eventTypeSpecs() []eventTypeSpec {
	return []eventTypeSpec{
		{Type: "run.start", Description: "CLI invocation and environment provenance", Data: RunStartData{}},
		{Type: "run.end", Description: "terminal aggregate status for one zuru command", Data: RunEndData{}},
		{Type: "version", Description: "zuru, minigo, and Go versions", Data: VersionData{}},
		{Type: "error", Description: "top-level command error", Data: ErrorEventData{}},
		{Type: "task.info", Description: "statically discovered task metadata", Data: TaskInfoData{}},
		{Type: "task.start", Description: "task invocation start", Data: TaskStartData{}},
		{Type: "task.end", Description: "task invocation result", Data: TaskEndData{}},
		{Type: "task.skip", Description: "deduplicated dependency invocation", Data: TaskSkipData{}},
		{Type: "dep.edge", Description: "dependency edge declared by a task", Data: DepEdgeData{}},
		{Type: "load.entry", Description: "entry file set and statically declared import closure", Data: LoadEntryData{}},
		{Type: "load.package", Description: "package materialization during loading", Data: LoadPackageData{}},
		{Type: "cmd.start", Description: "subprocess start", Data: CommandStartData{}},
		{Type: "cmd.stdout", Description: "subprocess stdout chunk", Data: CommandOutputData{}},
		{Type: "cmd.stderr", Description: "subprocess stderr chunk", Data: CommandOutputData{}},
		{Type: "cmd.end", Description: "subprocess result", Data: CommandEndData{}},
		{Type: "script.output", Description: "script stdout or stderr chunk", Data: ScriptOutputData{}},
		{Type: "log", Description: "structured task log", Data: LogData{}},
		{Type: "effect.start", Description: "traced filesystem effect start", Data: EffectStartData{}},
		{Type: "effect.end", Description: "traced filesystem effect result", Data: EffectEndData{}},
		{Type: "doctor.check", Description: "one doctor diagnostic check", Data: DoctorCheckData{}},
		{Type: "init.result", Description: "created starter Taskfile metadata", Data: InitResultData{}},
	}
}

// EventTypes returns the canonical registered event type names in registry order.
func EventTypes() []string {
	specs := eventTypeSpecs()
	out := make([]string, 0, len(specs))
	for _, spec := range specs {
		out = append(out, spec.Type)
	}
	return out
}

// SchemaDocument returns zuru's canonical event JSON Schema document. Event
// definitions live under $defs keyed by event type, and the root accepts any
// known event envelope.
func SchemaDocument() map[string]any {
	defs := map[string]any{}
	refs := make([]any, 0, len(eventTypeSpecs()))
	for _, spec := range eventTypeSpecs() {
		dataSchema := reflectJSONSchema(spec.Data, defs)
		defs[spec.Type] = map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []any{"v", "seq", "ts", "run_id", "type", "data"},
			"description":          spec.Description,
			"properties": map[string]any{
				"v":              map[string]any{"const": SchemaVersion},
				"seq":            map[string]any{"type": "integer", "minimum": 1},
				"ts":             map[string]any{"type": "string", "format": "date-time"},
				"run_id":         map[string]any{"type": "string"},
				"type":           map[string]any{"const": spec.Type},
				"span_id":        map[string]any{"type": "string"},
				"parent_span_id": map[string]any{"type": "string"},
				"task":           map[string]any{"type": "string"},
				"data":           dataSchema,
			},
		}
		refs = append(refs, map[string]any{"$ref": "#/$defs/" + spec.Type})
	}
	return map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"$id":     fmt.Sprintf("urn:zuru:events:v%d", SchemaVersion),
		"title":   "zuru event stream",
		"type":    "object",
		"anyOf":   refs,
		"$defs":   defs,
	}
}

// SchemaJSON returns the canonical event schema as indented JSON.
func SchemaJSON() ([]byte, error) {
	return json.MarshalIndent(SchemaDocument(), "", "  ")
}

func stripSchemaIDs(v any) any {
	switch x := v.(type) {
	case map[string]any:
		delete(x, "$id")
		for key, value := range x {
			x[key] = stripSchemaIDs(value)
		}
		return x
	case []any:
		for i, value := range x {
			x[i] = stripSchemaIDs(value)
		}
		return x
	default:
		return v
	}
}

func reflectJSONSchema(v any, defs map[string]any) map[string]any {
	schema := jsonschema.Reflect(v)
	raw, err := json.Marshal(schema)
	if err != nil {
		panic(err)
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		panic(err)
	}
	object = stripSchemaIDs(object).(map[string]any)
	delete(object, "$schema")
	if nested, ok := object["$defs"].(map[string]any); ok {
		for name, nestedSchema := range nested {
			if existing, exists := defs[name]; exists {
				existingJSON, _ := json.Marshal(existing)
				nestedJSON, _ := json.Marshal(nestedSchema)
				if string(existingJSON) != string(nestedJSON) {
					panic("conflicting schema definition " + name)
				}
				continue
			}
			defs[name] = nestedSchema
		}
		delete(object, "$defs")
	}
	return object
}
