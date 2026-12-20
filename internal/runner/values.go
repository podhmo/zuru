package runner

import (
	"errors"
	"fmt"
	"go/constant"
	"strconv"
	"strings"

	"github.com/podhmo/minigo/runtime"
)

func resultErr(v runtime.Value) error {
	switch x := v.(type) {
	case *runtime.GoValue:
		return runtime.ErrorOf(x)
	case *runtime.Tuple:
		if len(x.Elems) > 0 {
			return resultErr(x.Elems[len(x.Elems)-1])
		}
	}
	return nil
}

func strOf(v runtime.Value) string {
	switch x := v.(type) {
	case nil:
		return ""
	case *runtime.Named:
		return strOf(x.V)
	case *runtime.UConst:
		if nv, err := runtime.UConstNative(x); err == nil {
			return strOf(nv)
		}
		return fmt.Sprint(x)
	case string:
		return x
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case *runtime.GoValue:
		if nested, ok := x.V.(runtime.Value); ok {
			return strOf(nested)
		}
		return fmt.Sprint(x.V)
	case *runtime.Slice:
		return formatSlice(x)
	case runtime.Nil, *runtime.TypedNil, *runtime.IfaceNil:
		return "<nil>"
	default:
		return fmt.Sprint(x)
	}
}

func eventValue(v runtime.Value) any {
	switch x := v.(type) {
	case nil:
		return nil
	case *runtime.Named:
		return eventValue(x.V)
	case *runtime.UConst:
		if nv, err := runtime.UConstNative(x); err == nil {
			return eventValue(nv)
		}
		return strOf(x)
	case string, bool, int, int64, float64:
		return x
	case *runtime.GoValue:
		if nested, ok := x.V.(runtime.Value); ok {
			return eventValue(nested)
		}
		return x.V
	case *runtime.Slice:
		out := make([]any, 0, x.Len())
		for i := int64(0); i < x.Len(); i++ {
			var elem runtime.Value
			if x.Virtual() {
				elem = x.Zero
			} else {
				elem = x.Elems[int(i)]
			}
			out = append(out, eventValue(elem))
		}
		return out
	case runtime.Nil, *runtime.TypedNil, *runtime.IfaceNil:
		return nil
	default:
		return strOf(v)
	}
}

func eventArgs(args []runtime.Value) []any {
	out := make([]any, 0, len(args))
	for _, arg := range args {
		out = append(out, eventValue(arg))
	}
	return out
}

func formatSlice(s *runtime.Slice) string {
	var out strings.Builder
	out.WriteByte('[')
	for i := int64(0); i < s.Len(); i++ {
		if i > 0 {
			out.WriteByte(' ')
		}
		var elem runtime.Value
		if s.Virtual() {
			elem = s.Zero
		} else {
			elem = s.Elems[int(i)]
		}
		out.WriteString(strOf(elem))
	}
	out.WriteByte(']')
	return out.String()
}

func strArg(label string, args []runtime.Value, i int) (string, error) {
	if i >= len(args) {
		return "", argErr("%s needs arg %d", label, i+1)
	}
	s, ok := strVal(args[i])
	if !ok {
		return "", argErr("%s arg %d must be a string, got %s", label, i+1, kindOf(args[i]))
	}
	return s, nil
}

func strArgs(label string, args []runtime.Value, from int) ([]string, error) {
	out := make([]string, len(args))
	for i, a := range args {
		s, ok := strVal(a)
		if !ok {
			return nil, argErr("%s arg %d must be a string, got %s", label, from+i, kindOf(a))
		}
		out[i] = s
	}
	return out, nil
}

func strVal(v runtime.Value) (string, bool) {
	if n, ok := v.(*runtime.Named); ok {
		v = n.V
	}
	if u, ok := v.(*runtime.UConst); ok {
		if u.V.Kind() == constant.String {
			return constant.StringVal(u.V), true
		}
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func kindOf(v runtime.Value) string {
	switch x := v.(type) {
	case nil, runtime.Nil:
		return "nil"
	case *runtime.Named:
		if x.Typ != nil {
			return x.Typ.Name
		}
		return kindOf(x.V)
	case int64:
		return "int"
	case float64:
		return "float64"
	case bool:
		return "bool"
	case string:
		return "string"
	case *runtime.Function:
		return "func " + x.Name
	case *runtime.Closure:
		return "func literal"
	case *runtime.BuiltinFunc:
		return "builtin " + x.Name
	case *runtime.BoundMethod:
		return "bound method " + x.Fn.Name
	case *runtime.UConst:
		return x.DefaultName()
	default:
		return fmt.Sprintf("%T", v)
	}
}

type argError struct{ err error }

func (e *argError) Error() string { return e.err.Error() }
func (e *argError) Unwrap() error { return e.err }

func argErr(format string, args ...any) error {
	return &argError{err: fmt.Errorf(format, args...)}
}

func runtimeInt(v runtime.Value) (int64, error) {
	v = unwrapValue(v)
	if u, ok := v.(*runtime.UConst); ok {
		if u.V.Kind() == constant.Int {
			i, ok := constant.Int64Val(u.V)
			if ok {
				return i, nil
			}
		}
	}
	switch x := v.(type) {
	case int64:
		return x, nil
	case int:
		return int64(x), nil
	case int32:
		return int64(x), nil
	case uint64:
		return int64(x), nil
	}
	return 0, fmt.Errorf("not an int: %T", v)
}

func runtimeBytes(v runtime.Value) ([]byte, error) {
	v = unwrapValue(v)
	switch x := v.(type) {
	case string:
		return []byte(x), nil
	case []byte:
		return x, nil
	case *runtime.Slice:
		out := make([]byte, len(x.Elems))
		for i, e := range x.Elems {
			n, err := runtimeInt(e)
			if err != nil {
				return nil, err
			}
			out[i] = byte(n)
		}
		return out, nil
	}
	return nil, fmt.Errorf("not bytes: %T", v)
}

func errValue(err error) runtime.Value {
	if err == nil {
		return runtime.NIL
	}
	return &runtime.GoValue{V: err}
}

func errOf(err error) (runtime.Value, error) {
	var ae *argError
	if errors.As(err, &ae) {
		return nil, ae
	}
	if err != nil {
		return &runtime.GoValue{V: err}, nil
	}
	return runtime.NIL, nil
}
