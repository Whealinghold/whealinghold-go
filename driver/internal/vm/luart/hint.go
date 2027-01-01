package luart

import (
	"errors"
	"io/fs"
	"regexp"
	"strconv"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// callNonFunction is gopher-lua's message for `romm { ... }`: a call of a global that is not there.
// It does not name the global, so the hint reads the line the message points at.
var callNonFunction = regexp.MustCompile(`^(.+):(\d+): attempt to call a non-function object`)

// calledName finds a name that the line calls with ( { or a string and that the file's env has no
// value for.
var calledName = regexp.MustCompile(`(?:^|[^\w.:])([A-Za-z_]\w*)\s*[({"']`)

// hintMaxDistance is the largest edit distance that still counts as a typo, as in lode/util/suggest.lua.
const hintMaxDistance = 2

// hintConstructor adds "(did you mean 'room'?)" to the error of a builder file that called a
// global which is not there, when the name is near a function the prelude gave this file. Any
// other error, and a file with no prelude, come back unchanged.
func (r *Runtime) hintConstructor(err error, env *lua.LTable) error {
	var api *lua.ApiError
	if env == nil || !errors.As(err, &api) {
		return err
	}
	msg := api.Object.String()
	m := callNonFunction.FindStringSubmatch(msg)
	if m == nil {
		return err
	}
	line, _ := strconv.Atoi(m[2])
	src, rerr := fs.ReadFile(r.root.FS(), m[1])
	if rerr != nil {
		return err
	}
	lines := strings.Split(string(src), "\n")
	if line < 1 || line > len(lines) {
		return err
	}
	var names []string // the functions the prelude gave this file
	if mt, ok := env.Metatable.(*lua.LTable); ok {
		if pre, ok := mt.RawGetString("__index").(*lua.LTable); ok {
			pre.ForEach(func(k, v lua.LValue) {
				if name, isStr := k.(lua.LString); isStr && v.Type() == lua.LTFunction {
					names = append(names, string(name))
				}
			})
		}
	}
	best, bd := "", hintMaxDistance+1
	for _, c := range calledName.FindAllStringSubmatch(lines[line-1], -1) {
		if r.L.GetField(env, c[1]) != lua.LNil {
			continue
		}
		for _, n := range names {
			if d := editDistance(c[1], n); d < bd {
				best, bd = n, d
			}
		}
	}
	if best == "" {
		return err
	}
	out := *api
	out.Object = lua.LString(msg + " (did you mean '" + best + "'?)")
	return &out
}

// editDistance is the Levenshtein distance of a and b.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
