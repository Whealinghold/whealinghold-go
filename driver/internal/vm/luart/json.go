package luart

import (
	"encoding/json"
	"fmt"
	"math"

	lua "github.com/yuin/gopher-lua"
)

const maxDecodeJSON = 64 << 10 // longest text json_decode takes

const maxJSONDepth = 16 // also stops a table that contains itself

// toJSON turns a Lua value into JSON. A table with keys 1..n and nothing else
// is an array; any other table is an object, and an empty table is {}.
// Functions, userdata and non-finite numbers are errors.
//
// isObj reports a registered object, which is refused: it is a handle, not data.
func toJSON(v lua.LValue, depth int, isObj func(*lua.LTable) bool, path string) (any, error) {
	if depth > maxJSONDepth {
		return nil, fmt.Errorf("value nested too deeply (or contains itself)")
	}
	switch v := v.(type) {
	case *lua.LNilType:
		return nil, nil
	case lua.LBool:
		return bool(v), nil
	case lua.LString:
		return string(v), nil
	case lua.LNumber:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("cannot encode %v", f)
		}
		return json.Number(v.String()), nil
	case *lua.LTable:
		if isObj != nil && isObj(v) {
			return nil, fmt.Errorf("value%s is an object; save its path or id", path)
		}
		if n := v.Len(); n > 0 && countKeys(v) == n {
			arr := make([]any, n)
			for i := range arr {
				x, err := toJSON(v.RawGetInt(i+1), depth+1, isObj, fmt.Sprintf("%s[%d]", path, i+1))
				if err != nil {
					return nil, err
				}
				arr[i] = x
			}
			return arr, nil
		}
		obj := make(map[string]any)
		var err error
		v.ForEach(func(k, val lua.LValue) {
			if err != nil {
				return
			}
			ks, ok := k.(lua.LString)
			if !ok {
				err = fmt.Errorf("object keys must be strings, got %s", k.Type())
				return
			}
			obj[string(ks)], err = toJSON(val, depth+1, isObj, path+"."+string(ks))
		})
		return obj, err
	}
	return nil, fmt.Errorf("cannot encode a %s", v.Type())
}

func countKeys(t *lua.LTable) (n int) {
	t.ForEach(func(lua.LValue, lua.LValue) { n++ })
	return n
}
