package luart

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/parse"
)

const (
	efunDoc   = "../../../../doc/contracts/efuns.md"
	stubFile  = "../../../../lib/stubs/efuns.lua"
	libRoot   = "../../../../lib"
	docHeader = "## `"
)

var (
	docSig  = regexp.MustCompile("`([a-z_]+)\\(([^`]*)\\)`")
	stubSig = regexp.MustCompile(`(?m)^function ([a-z_]+)\(([^)]*)\) end$`)
)

// params normalises "id, text", `[seconds]` and `"method"` to bare names.
func params(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.Trim(strings.TrimSpace(p), `[]"`); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func sigs(t *testing.T, re *regexp.Regexp, text string) map[string][]string {
	t.Helper()
	m := map[string][]string{}
	for _, g := range re.FindAllStringSubmatch(text, -1) {
		m[g[1]] = params(g[2])
	}
	return m
}

// TestEfunStubs fails when lib/stubs/efuns.lua, doc/contracts/efuns.md and the
// efuns the runtime registers differ in name or parameter list.
func TestEfunStubs(t *testing.T) {
	docText, err := os.ReadFile(efunDoc)
	if err != nil {
		t.Fatal(err)
	}
	var heads []string
	for l := range strings.Lines(string(docText)) {
		if strings.HasPrefix(l, docHeader) {
			heads = append(heads, l)
		}
	}
	doc := sigs(t, docSig, strings.Join(heads, ""))
	stubText, err := os.ReadFile(stubFile)
	if err != nil {
		t.Fatal(err)
	}
	stub := sigs(t, stubSig, string(stubText))

	rt, _, _ := newRT(t, map[string]string{"master.lua": "local M = {}\n" + stubs}, 0)
	base := lua.NewState()
	defer base.Close()
	live := map[string]bool{}
	rt.L.G.Global.ForEach(func(k, v lua.LValue) {
		if f, ok := v.(*lua.LFunction); ok && f.IsG && base.GetGlobal(k.String()) == lua.LNil {
			live[k.String()] = true
		}
	})

	for name := range live {
		if _, ok := stub[name]; !ok {
			t.Errorf("efun %s is registered but has no stub", name)
		}
		if _, ok := doc[name]; !ok {
			t.Errorf("efun %s is registered but not documented as a heading in efuns.md", name)
		}
	}
	for name, ps := range stub {
		if !live[name] {
			t.Errorf("stub %s is not a registered efun", name)
		}
		if d, ok := doc[name]; ok && !slices.Equal(d, ps) {
			t.Errorf("stub %s(%v) differs from efuns.md %s(%v)", name, ps, name, d)
		}
	}
	for name := range doc {
		if !live[name] {
			t.Errorf("efuns.md documents %s but it is not registered", name)
		}
	}
}

// TestLuaCheck is `just lua-check`: every lib file must parse, and must be
// free of tabs-after-code noise (trailing whitespace) and CRLF line ends.
func TestLuaCheck(t *testing.T) {
	n := 0
	err := filepath.WalkDir(libRoot, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ".lua" {
			return err
		}
		n++
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if _, err := parse.Parse(strings.NewReader(string(b)), p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
		if strings.Contains(string(b), "\r\n") {
			t.Errorf("%s: CRLF line ends", p)
		}
		for i, l := range strings.Split(string(b), "\n") {
			if l != strings.TrimRight(l, " \t") {
				t.Errorf("%s:%d: trailing whitespace", p, i+1)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("no lua files found under lib/")
	}
}
