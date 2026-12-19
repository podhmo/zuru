package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/podhmo/zuru/internal/runner"
)

func parseTaskJSON(text string) (runner.TaskSpec, error) {
	var spec runner.TaskSpec
	seen := map[string]bool{}
	err := jsonObjectFields([]byte(text), func(key string, raw json.RawMessage) error {
		if seen[key] {
			return fmt.Errorf("duplicate field %q", key)
		}
		seen[key] = true
		switch key {
		case "name":
			return json.Unmarshal(raw, &spec.Name)
		case "args":
			return json.Unmarshal(raw, &spec.Args)
		case "params":
			params, err := parseTaskParamsJSON(raw)
			if err != nil {
				return err
			}
			spec.Params = params
			spec.HasParams = true
			return nil
		default:
			return fmt.Errorf("unknown field %q", key)
		}
	})
	if err != nil {
		return spec, err
	}
	if spec.Name == "" {
		return spec, fmt.Errorf("name is required")
	}
	if spec.Args != nil && spec.Params != nil {
		return spec, fmt.Errorf("args and params cannot be combined")
	}
	return spec, nil
}

func parseTaskParamsJSON(raw json.RawMessage) (map[string]any, error) {
	params := map[string]any{}
	err := jsonObjectFields(raw, func(key string, value json.RawMessage) error {
		if _, exists := params[key]; exists {
			return fmt.Errorf("duplicate param %q", key)
		}
		var v any
		if err := json.Unmarshal(value, &v); err != nil {
			return fmt.Errorf("invalid param %q: %w", key, err)
		}
		params[key] = v
		return nil
	})
	if err != nil {
		return nil, err
	}
	return params, nil
}

func jsonObjectFields(data []byte, fn func(key string, raw json.RawMessage) error) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return fmt.Errorf("want JSON object")
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyTok.(string)
		if !ok {
			return fmt.Errorf("object key is not a string")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		if err := fn(key, raw); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	if tok, err := dec.Token(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("trailing JSON value %v", tok)
		}
		return err
	}
	return nil
}
