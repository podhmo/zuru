package runner

import (
	"fmt"
	"math"
	"strconv"

	"github.com/podhmo/minigo/runtime"
)

type UsageError struct{ Message string }

func (e *UsageError) Error() string { return e.Message }

func usageErrorf(format string, args ...any) error {
	return &UsageError{Message: fmt.Sprintf(format, args...)}
}

func buildTaskArgs(spec TaskSpec, info TaskInfo) ([]runtime.Value, error) {
	if spec.HasParams {
		return buildNamedTaskArgs(spec, info)
	}
	return buildOrderedTaskArgs(spec, info)
}

func buildOrderedTaskArgs(spec TaskSpec, info TaskInfo) ([]runtime.Value, error) {
	params := info.Params
	variadic := len(params) != 0 && params[len(params)-1].Variadic
	fixed := len(params)
	if variadic {
		fixed--
	}
	if variadic {
		if len(spec.Args) < fixed {
			return nil, usageErrorf("task %s takes at least %d positional args, got %d", spec.Name, fixed, len(spec.Args))
		}
	} else if len(spec.Args) != len(params) {
		return nil, usageErrorf("task %s takes %d args (%v), got %d", spec.Name, len(params), paramNames(params), len(spec.Args))
	}
	out := make([]runtime.Value, 0, len(spec.Args))
	for i, param := range params {
		if param.Variadic {
			for j, raw := range spec.Args[fixed:] {
				v, err := convertTaskArg(raw, TaskParam{Name: param.Name, Type: "string"}, spec.Positional)
				if err != nil {
					return nil, usageErrorf("task %s variadic arg %d: %v", spec.Name, j+1, err)
				}
				out = append(out, v)
			}
			break
		}
		if i >= len(spec.Args) {
			break
		}
		v, err := convertTaskArg(spec.Args[i], param, spec.Positional)
		if err != nil {
			return nil, usageErrorf("task %s arg %s: %v", spec.Name, param.Name, err)
		}
		out = append(out, v)
	}
	return out, nil
}

func buildNamedTaskArgs(spec TaskSpec, info TaskInfo) ([]runtime.Value, error) {
	known := map[string]bool{}
	for _, p := range info.Params {
		known[p.Name] = true
	}
	for name := range spec.Params {
		if !known[name] {
			return nil, usageErrorf("task %s has no parameter %q", spec.Name, name)
		}
	}
	out := make([]runtime.Value, 0, len(info.Params))
	for _, param := range info.Params {
		raw, ok := spec.Params[param.Name]
		if !ok {
			if param.Variadic {
				continue
			}
			return nil, usageErrorf("task %s missing required parameter %q", spec.Name, param.Name)
		}
		if param.Variadic {
			items, err := stringListValue(raw)
			if err != nil {
				return nil, usageErrorf("task %s param %s: variadic string parameter needs a JSON string array", spec.Name, param.Name)
			}
			for _, item := range items {
				out = append(out, item)
			}
			continue
		}
		v, err := convertTaskArg(raw, param, false)
		if err != nil {
			return nil, usageErrorf("task %s param %s: %v", spec.Name, param.Name, err)
		}
		out = append(out, v)
	}
	return out, nil
}

func convertTaskArg(raw any, param TaskParam, positional bool) (runtime.Value, error) {
	if positional {
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("positional arg is not a string")
		}
		switch param.Type {
		case "string":
			return s, nil
		case "bool":
			v, err := strconv.ParseBool(s)
			if err != nil {
				return nil, fmt.Errorf("cannot parse %q as bool", s)
			}
			return v, nil
		case "int":
			v, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("cannot parse %q as int", s)
			}
			return v, nil
		case "[]string":
			return nil, fmt.Errorf("[]string cannot be passed positionally; use --task-json")
		}
	}
	switch param.Type {
	case "string":
		v, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("want string, got %s", jsonTypeName(raw))
		}
		return v, nil
	case "bool":
		v, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("want bool, got %s", jsonTypeName(raw))
		}
		return v, nil
	case "int":
		if v, ok := raw.(int64); ok {
			return v, nil
		}
		v, ok := raw.(float64)
		if !ok {
			return nil, fmt.Errorf("want integer number, got %s", jsonTypeName(raw))
		}
		if math.Trunc(v) != v {
			return nil, fmt.Errorf("want integer number, got %v", v)
		}
		if v > math.MaxInt64 || v < math.MinInt64 {
			return nil, fmt.Errorf("integer number out of range: %v", v)
		}
		return int64(v), nil
	case "[]string":
		items, err := stringListValue(raw)
		if err != nil {
			return nil, fmt.Errorf("want string array, got %s", jsonTypeName(raw))
		}
		elems := make([]runtime.Value, len(items))
		for i, item := range items {
			elems[i] = item
		}
		return runtime.NewSlice(elems, nil), nil
	}
	return nil, fmt.Errorf("unsupported task parameter type %s", param.Type)
}

func stringListValue(raw any) ([]string, error) {
	switch xs := raw.(type) {
	case []string:
		return append([]string(nil), xs...), nil
	case []any:
		out := make([]string, len(xs))
		for i, x := range xs {
			s, ok := x.(string)
			if !ok {
				return nil, fmt.Errorf("item %d is %s, not string", i+1, jsonTypeName(x))
			}
			out[i] = s
		}
		return out, nil
	}
	return nil, fmt.Errorf("not a string array")
}

func jsonTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "bool"
	case float64, int64:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func paramNames(params []TaskParam) []string {
	out := make([]string, len(params))
	for i, p := range params {
		out[i] = p.Name
	}
	return out
}
