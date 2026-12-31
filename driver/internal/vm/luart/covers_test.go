package luart

import (
	"fmt"
	"strings"
	"testing"
)

// coversRT runs expr (Lua, with Covers in scope) and returns its string result.
func coversRT(t *testing.T, expr string) string {
	t.Helper()
	rt, _, _ := realRT(t, map[string]string{"t/probe.lua": `local Covers = load_object("lode/util/covers")
local function show(parts, err)
  if not parts then return "ERR " .. err end
  local o = {}
  for i, p in ipairs(parts) do
    o[i] = p.kind .. "@" .. tostring(p.layer) .. "*" .. p.count .. (p.all and "all" or "") .. (p.optional and "?" or "")
  end
  return table.concat(o, " ")
end
local P = {}
function P:run() return ` + expr + ` end
return P`})
	got, err := call_(rt, t)
	if err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	return got
}

func TestParseCoversForms(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"head"}`, "head@base*1"},
		{`{"torso@outer"}`, "torso@outer*1"},
		{`{"foot*2"}`, "foot@base*2"},
		{`{"leg@base*4"}`, "leg@base*4"},
		{`{"foot@base*all"}`, "foot@base*1all"},
		{`{"head", "arm?"}`, "head@base*1 arm@base*1?"},
		{`{"head", "arm@outer*2?"}`, "head@base*1 arm@outer*2?"},
		{`{"leg*4"}`, "leg@base*4"},
		{`{"torso@under", "torso@outer"}`, "torso@under*1 torso@outer*1"},
	} {
		if got := coversRT(t, "show(Covers.parse_covers("+c.in+"))"); got != c.want {
			t.Errorf("%s: got %q, want %q", c.in, got, c.want)
		}
	}
}

func TestParseCoversErrorsNameTheEntry(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"head", "hnd"}`, "ERR covers[2]: unknown kind 'hnd' (did you mean 'hand'?)"},
		{`{"torso@oter"}`, "ERR covers[1]: unknown layer 'oter' (did you mean 'outer'?)"},
		{`{"zzzzzz"}`, "ERR covers[1]: unknown kind 'zzzzzz'"},
		{`{}`, "ERR covers: must have at least one entry"},
		{`{"arm?"}`, "ERR covers: needs at least one part without '?'"},
		{`{"foot*0"}`, "ERR covers[1]: count must be 1 to 16: 'foot*0'"},
		{`{"foot*17"}`, "ERR covers[1]: count must be 1 to 16: 'foot*17'"},
		{`{"foot*x"}`, "ERR covers[1]: bad count 'x' (use *N or *all)"},
		{`{"foot*all*2"}`, "ERR covers[1]: bad count 'all*2' (use *N or *all)"},
		{`{"foot*2all"}`, "ERR covers[1]: bad count '2all' (use *N or *all)"},
		{`{"foot", "foot@base*2"}`, "ERR covers[2]: 'foot@base' is listed twice"},
		{`{"head", 5}`, "ERR covers[2]: must be a string"},
		{`{"@outer"}`, "ERR covers[1]: is not kind[@layer][*N|*all][?]: '@outer'"},
		{`{"head@"}`, "ERR covers[1]: has an empty layer: 'head@'"},
		{`{"head??"}`, "ERR covers[1]: is not kind[@layer][*N|*all][?]: 'head??'"},
		{`{"head", "head@under", "arm", "arm@under", "leg", "leg@under", "foot", "foot@under", "hand"}`, "ERR covers: at most 8 entries"},
		{`"head"`, "ERR covers: must be a list of strings"},
	} {
		if got := coversRT(t, "show(Covers.parse_covers("+c.in+"))"); got != c.want {
			t.Errorf("%s: got %q, want %q", c.in, got, c.want)
		}
	}
}

func TestParseCountsForms(t *testing.T) {
	const f = `local r, e = Covers.parse_counts(%s) if not r then return e end local o = {} for i, p in ipairs(r) do o[i] = p.kind .. "*" .. p.count end return table.concat(o, " ")`
	for _, c := range []struct{ in, want string }{
		{`{"head", "arm*2", "leg*16"}`, "head*1 arm*2 leg*16"},
		{`{"arm@outer"}`, "body[1]: takes only kind or kind*N: 'arm@outer'"},
		{`{"arm*all"}`, "body[1]: takes only kind or kind*N: 'arm*all'"},
		{`{"arm?"}`, "body[1]: takes only kind or kind*N: 'arm?'"},
		{`{"arm*17"}`, "body[1]: count must be 1 to 16: 'arm*17'"},
		{`{"hnd"}`, "body[1]: unknown kind 'hnd' (did you mean 'hand'?)"},
		{`{}`, "body: must have at least one entry"},
	} {
		expr := "(function() " + fmt.Sprintf(f, c.in) + " end)()"
		if got := coversRT(t, expr); got != c.want {
			t.Errorf("%s: got %q, want %q", c.in, got, c.want)
		}
	}
	if got := coversRT(t, `select(2, Covers.parse_counts({"hnd"}, "species.body"))`); got != "species.body[1]: unknown kind 'hnd' (did you mean 'hand'?)" {
		t.Errorf("label: %q", got)
	}
	if got := coversRT(t, `(function() local t = {} for i = 1, 33 do t[i] = "arm" end return select(2, Covers.parse_counts(t)) end)()`); got != "body: at most 32 entries" {
		t.Errorf("max: %q", got)
	}
}

func TestParseNeverRaises(t *testing.T) {
	got := coversRT(t, `(function()
  local alphabet = {"a","h","e","d","@","*","?","1","9","all","under","outer","head","foot","arm"," ","", "\n", "%"}
  local seed = 7
  local function rnd(n) seed = (seed * 1103515245 + 12345) % 2147483648 return seed % n + 1 end
  for _ = 1, 50 do
    local s = {}
    for _ = 1, rnd(6) do s[#s + 1] = alphabet[rnd(#alphabet)] end
    local list = {table.concat(s), alphabet[rnd(#alphabet)]}
    local ok1 = pcall(Covers.parse_covers, list)
    local ok2 = pcall(Covers.parse_counts, list)
    if not (ok1 and ok2) then return "raised on " .. table.concat(s) end
  end
  for _, v in ipairs({1, true, {}, {{}}, {1}, {true}}) do
    if not (pcall(Covers.parse_covers, v) and pcall(Covers.parse_counts, v)) then return "raised on odd input" end
  end
  return "ok"
end)()`)
	if got != "ok" {
		t.Fatal(got)
	}
}

// A kind is part of a saved slot id: it must be a short lower-case word that does not end in a
// digit (doc/lib/slots.md), checked where the vocabulary enters.
func TestKindRulesRejectBadVocabulary(t *testing.T) {
	cases := []struct{ name, kind, want string }{
		{"hyphen", `"third-eye"`, "kind third-eye must match"},
		{"capital", `"Eye"`, "did you mean 'eye'"},
		{"trailing digit", `"foot1"`, "must not end in a digit"},
		{"empty", `""`, "must match"},
		{"too long", `string.rep("a", 25)`, "must match"},
		{"space", `"eye socket"`, "must match"},
		{"number", `5`, "must match"},
	}
	for _, c := range cases {
		cfg := `{ kinds = { "head", ` + c.kind + ` }, layers = { "base" }, default_layer = "base" }`
		for fn, args := range map[string]string{"parse_covers": `{ "head" }, ` + cfg, "parse_counts": `{ "head" }, nil, ` + cfg} {
			got := coversRT(t, `(function() local ok, err = Covers.`+fn+`(`+args+`) return err or "none" end)()`)
			if !strings.Contains(got, c.want) {
				t.Errorf("%s/%s: got %q, want it to contain %q", c.name, fn, got, c.want)
			}
		}
	}
	good := `{ kinds = { "head", "a_b", string.rep("a", 24) }, layers = { "base" }, default_layer = "base" }`
	if got := coversRT(t, `show(Covers.parse_covers({ "a_b" }, `+good+`))`); got != "a_b@base*1" {
		t.Errorf("valid kinds: %q", got)
	}
}
