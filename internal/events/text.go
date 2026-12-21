package events

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Format selects the stdout representation for events.
type Format int

const (
	FormatJSONL Format = iota
	FormatText
)

func ParseFormat(value string) (Format, error) {
	switch strings.ToLower(value) {
	case "jsonl":
		return FormatJSONL, nil
	case "text":
		return FormatText, nil
	default:
		return FormatJSONL, fmt.Errorf("unknown format %q (want jsonl or text)", value)
	}
}

type textRenderer struct {
	seenCommandErrors int
	seenErrors        map[string]int
}

func (r *textRenderer) renderJSON(jsonLine []byte) []byte {
	var ev struct {
		Type string         `json:"type"`
		Task string         `json:"task"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(jsonLine, &ev); err != nil {
		return nil
	}
	return []byte(r.render(ev.Type, ev.Task, ev.Data))
}

func (r *textRenderer) render(typ, task string, data map[string]any) string {
	switch typ {
	case "script.output":
		return stringField(data, "text")
	case "cmd.stdout", "cmd.stderr":
		return withNewline(stringField(data, "text"))
	case "log":
		return withNewline(stringField(data, "message"))
	case "cmd.start":
		command := shellJoin(data["argv"])
		if command == "" {
			return ""
		}
		prefix := "$ "
		if boolField(data, "dry_run") {
			prefix = "[dry-run] $ "
		} else if stringField(data, "command_mode") == "replay" {
			prefix = "[replay] $ "
		}
		if dir := stringField(data, "dir"); dir != "" && dir != "." {
			return prefix + "(cd " + shellQuote(dir) + ") " + command + "\n"
		}
		return prefix + command + "\n"
	case "task.start":
		name := stringField(data, "name")
		if name == "" {
			name = task
		}
		if name == "" {
			return ""
		}
		line := "==> " + name
		if args, ok := data["args"].([]any); ok && len(args) != 0 {
			if encoded, err := json.Marshal(args); err == nil {
				line += " " + string(encoded)
			}
		}
		return line + "\n"
	case "task.skip":
		name := stringField(data, "name")
		if name == "" {
			return ""
		}
		line := "-- skipping " + name
		if reason := stringField(data, "reason"); reason != "" {
			line += " (" + reason + ")"
		}
		return line + "\n"
	case "effect.start":
		op := stringField(data, "op")
		path := stringField(data, "path")
		if op == "" && path == "" {
			return ""
		}
		line := "effect: " + strings.TrimSpace(op+" "+path)
		if boolField(data, "dry_run") {
			line = "[dry-run] " + line
		}
		return line + "\n"
	case "cmd.end", "effect.end":
		if typ == "cmd.end" && errorKind(data) == "command" {
			r.seenCommandErrors++
		}
		return formatEmbeddedError(data)
	case "task.end":
		if errorKind(data) == "command" {
			return ""
		}
		r.rememberError(data)
		return formatEmbeddedError(data)
	case "error":
		if errorKind(data) == "command" && r.seenCommandErrors != 0 {
			r.seenCommandErrors--
			return ""
		}
		if r.consumeRememberedError(data) {
			return ""
		}
		return formatEmbeddedError(data)
	case "task.info":
		return formatTaskInfo(data)
	case "doctor.check":
		return formatDoctorCheck(data)
	case "init.result":
		return formatInitResult(data)
	case "version":
		return formatVersion(data)
	case "help":
		return withNewline(stringField(data, "text"))
	case "run.end":
		status := stringField(data, "status")
		if status == "" || status == "ok" {
			return ""
		}
		line := fmt.Sprintf("run %s (exit code %v)", status, data["exit_code"])
		if path := stringField(data, "diagnostic_log_path"); path != "" {
			line += "\n  diagnostic log: " + path
		}
		if boolField(data, "diagnostic_log_incomplete") {
			line += "\n  diagnostic log is incomplete"
		}
		return line + "\n"
	default:
		return ""
	}
}

func (r *textRenderer) rememberError(data map[string]any) {
	key := errorSignature(data)
	if key == "" {
		return
	}
	if r.seenErrors == nil {
		r.seenErrors = map[string]int{}
	}
	r.seenErrors[key]++
}

func (r *textRenderer) consumeRememberedError(data map[string]any) bool {
	key := errorSignature(data)
	if key == "" || r.seenErrors[key] == 0 {
		return false
	}
	r.seenErrors[key]--
	return true
}

func errorSignature(data map[string]any) string {
	errObj, ok := data["error"].(map[string]any)
	if !ok {
		return ""
	}
	kind := stringField(errObj, "kind")
	message := stringField(errObj, "message")
	cause := stringField(errObj, "cause")
	if kind == "" && message == "" && cause == "" {
		return ""
	}
	return kind + "\x00" + message + "\x00" + cause
}

func errorKind(data map[string]any) string {
	errObj, ok := data["error"].(map[string]any)
	if !ok {
		return ""
	}
	return stringField(errObj, "kind")
}

func formatEmbeddedError(data map[string]any) string {
	errObj, ok := data["error"].(map[string]any)
	if !ok {
		return ""
	}
	kind := stringField(errObj, "kind")
	message := stringField(errObj, "message")
	if message == "" {
		message = stringField(errObj, "cause")
	}
	if message == "" {
		return ""
	}
	line := "error"
	if kind != "" {
		line += "[" + kind + "]"
	}
	line += ": " + message
	if operation := stringField(errObj, "operation"); operation != "" && !strings.Contains(message, operation) {
		line += " (" + operation + ")"
	}
	return line + "\n"
}

func formatTaskInfo(data map[string]any) string {
	name := stringField(data, "name")
	if name == "" {
		return ""
	}
	line := name + "(" + formatTaskParams(data["params"]) + ")"
	if doc := stringField(data, "doc"); doc != "" {
		doc = strings.TrimPrefix(doc, name+" ")
		line += "  " + doc
	}
	return line + "\n"
}

func formatTaskParams(v any) string {
	params, ok := v.([]any)
	if !ok {
		return ""
	}
	parts := make([]string, 0, len(params))
	for _, item := range params {
		param, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := stringField(param, "name")
		typ := stringField(param, "type")
		if boolField(param, "variadic") {
			typ = "..." + typ
		}
		if name == "" {
			parts = append(parts, typ)
		} else {
			parts = append(parts, strings.TrimSpace(name+" "+typ))
		}
	}
	return strings.Join(parts, ", ")
}

func formatDoctorCheck(data map[string]any) string {
	status := stringField(data, "status")
	check := stringField(data, "check")
	message := stringField(data, "message")
	if check == "" && message == "" {
		return ""
	}
	line := "[" + status + "] " + check
	if message != "" {
		line += ": " + message
	}
	if hint := stringField(data, "hint"); hint != "" {
		line += "\n  hint: " + hint
	}
	return line + "\n"
}

func formatInitResult(data map[string]any) string {
	file := stringField(data, "file")
	if file == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("created " + file + "\n")
	if next, ok := data["next"].([]any); ok && len(next) != 0 {
		b.WriteString("next:\n")
		for _, item := range next {
			b.WriteString("  - ")
			b.WriteString(fmt.Sprint(item))
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func formatVersion(data map[string]any) string {
	var lines []string
	if v := stringField(data, "zuru"); v != "" {
		line := "zuru " + v
		if revision := stringField(data, "zuru_revision"); revision != "" {
			line += " (" + revision
			if boolField(data, "zuru_revision_dirty") {
				line += ", dirty"
			}
			line += ")"
		}
		lines = append(lines, line)
	}
	if v := stringField(data, "minigo"); v != "" {
		lines = append(lines, "minigo "+v)
	}
	if v := stringField(data, "go"); v != "" {
		lines = append(lines, "go "+v)
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

func shellJoin(v any) string {
	items, ok := v.([]any)
	if !ok {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, shellQuote(fmt.Sprint(item)))
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if strings.IndexFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\'' || r == '"' || r == '$' || r == '\\'
	}) == -1 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func stringField(data map[string]any, key string) string {
	v, _ := data[key].(string)
	return v
}

func boolField(data map[string]any, key string) bool {
	v, _ := data[key].(bool)
	return v
}

func withNewline(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}
