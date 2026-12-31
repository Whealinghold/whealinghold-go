package luart

import (
	"strings"
	"testing"
)

func slotsRT(t *testing.T, extra map[string]string, call string) string {
	t.Helper()
	files := map[string]string{"t/probe.lua": `local Config = load_object("lode/util/config")
local P = {}
function P:run() return ` + call + ` end
return P`}
	for k, v := range extra {
		files[k] = v
	}
	rt, _, _ := realRT(t, files)
	got, err := call_(rt, t)
	if err != nil {
		t.Fatalf("%s: %v", call, err)
	}
	return got
}

func TestSlotsAndTagsDefaults(t *testing.T) {
	if got := slotsRT(t, nil, `table.concat(Config.get("slots").layers, ",")`); got != "under,base,outer" {
		t.Errorf("layers: %q", got)
	}
	if got := slotsRT(t, nil, `#Config.get("slots").kinds .. Config.get("slots").default_layer .. tostring(Config.get("slots").default_species)`); got != "19basenil" {
		t.Errorf("kinds/default: %q", got)
	}
	if got := slotsRT(t, nil, `tostring(Config.get("tags").list)`); got != "nil" {
		t.Errorf("tags.list: %q", got)
	}
}

func TestSlotsAndTagsGameOverlay(t *testing.T) {
	cfg := map[string]string{
		"game/config/slots.lua": `return { kinds = {"torso", "implant"}, layers = {"skin", "suit", "armour"}, default_layer = "suit" }`,
		"game/config/tags.lua":  `return { list = {"synthetic"} }`,
	}
	if got := slotsRT(t, cfg, `table.concat(Config.get("slots").kinds, ",") .. "|" .. table.concat(Config.get("slots").layers, ",") .. "|" .. Config.get("slots").default_layer`); got != "torso,implant|skin,suit,armour|suit" {
		t.Errorf("slots overlay: %q", got)
	}
	if got := slotsRT(t, cfg, `Config.get("tags").list[1]`); got != "synthetic" {
		t.Errorf("tags overlay: %q", got)
	}
}

func TestSlotsBrokenGameFileRaises(t *testing.T) {
	rt, _, _ := realRT(t, map[string]string{
		"game/config/slots.lua": `return {`,
		"t/probe.lua": `local Config = load_object("lode/util/config")
local P = {}
function P:run() return Config.get("slots").default_layer end
return P`,
	})
	if _, err := call_(rt, t); err == nil {
		t.Fatal("broken game/config/slots.lua did not raise")
	}
}

// Wearing (Phase 4, doc/lib/slots.md). Wearers are NPCs with a species; items are plain classes
// with raw `covers` strings (the item { } field arrives in a later phase).
func wearItem(covers ...string) string {
	q := make([]string, len(covers))
	for i, c := range covers {
		q[i] = `"` + c + `"`
	}
	return `return setmetatable({ name = "ITEM", desc = "x", covers = { ` + strings.Join(q, ", ") + ` } }, { __index = inherit("lode/std/item") })`
}

func wearFiles() map[string]string {
	f := map[string]string{
		"t/human.lua":   `return npc { name = "Ann", desc = "a", species = "humanoid" }`,
		"t/centaur.lua": `return npc { name = "Chi", desc = "a", species = "centaur" }`,
		"t/snake.lua":   `return npc { name = "Sid", desc = "a", species = "serpentine" }`,
		"t/room.lua":    `return room { name = "Room", desc = "A room." }`,
		"t/cyborg.lua":  `return npc { name = "Cy", desc = "a", species = "cyborg" }`,
	}
	for k, v := range speciesFiles {
		if k != "game/config/slots.lua" {
			f[k] = v
		}
	}
	items := map[string][]string{
		"helm": {"head"}, "breastplate": {"torso"}, "cloak": {"torso@outer"}, "boots": {"foot*2"},
		"barding": {"leg@base*4"}, "hooves": {"foot@base*all"}, "plate": {"torso", "arm?"},
		"sleeves": {"arm"}, "implants": {"implant*2"}, "mixed": {"head", "wing"},
		"suit": {"torso"}, "plating": {"torso@armour"}, "visor": {"head@armour"},
	}
	for n, c := range items {
		f["t/i_"+n+".lua"] = strings.Replace(wearItem(c...), "ITEM", n, 1)
	}
	return f
}

const cyborgCfg = `return { kinds = {"head", "torso", "arm", "hand", "leg", "foot", "implant"}, layers = {"skin", "suit", "armour"}, default_layer = "suit" }`

// wearRT runs a Lua function body with helpers: who(path), item(path, wearer).
func wearRT(t *testing.T, cfg string, body string) string {
	t.Helper()
	files := wearFiles()
	files["game/config/slots.lua"] = "return {}"
	if cfg != "" {
		files["game/config/slots.lua"] = cfg
	}
	expr := `(function()
local function who(p) return clone_object("t/" .. p) end
local function item(p, w) local i = clone_object("t/i_" .. p) local ok, why = i:move(w) if not ok then error("carry: " .. tostring(why)) end return i end
local function worn(i) return i.worn and table.concat(i.worn, ",") or "-" end
local function res(ok, why) return tostring(ok) .. (why and (":" .. why) or "") end
` + body + `
end)()`
	return specRT(t, files, expr)
}

func TestWearRoundTripAndAllOrNothing(t *testing.T) {
	cases := []struct{ name, cfg, body, want string }{
		{"round trip", "", `local a, h = who("human"), nil h = item("helm", a)
local r1 = res(a:wear(h)) local w1 = worn(h) local r2 = res(a:unwear(h)) return r1 .. "|" .. w1 .. "|" .. r2 .. "|" .. worn(h)`,
			"true:You wear helm.|head1|true:You remove helm.|-"},
		{"all or nothing", "", `local a = who("human") local m = item("mixed", a) local r = res(a:wear(m)) return r .. "|" .. worn(m)`,
			"false:You have no wings to wear that on.|-"},
		{"not carried", "", `local a, r = who("human"), who("human") local h = clone_object("t/i_helm") return res(a:wear(h))`,
			"false:You are not carrying that."},
		{"already worn", "", `local a = who("human") local h = item("helm", a) a:wear(h) return res(a:wear(h))`,
			"false:You are already wearing helm."},
		{"not worn", "", `local a = who("human") local h = item("helm", a) return res(a:unwear(h))`,
			"false:You are not wearing helm."},
		{"first free in body order", "", `local a = who("human") local b = item("boots", a) a:wear(b) return worn(b)`, "foot1,foot2"},
		{"two pairs on four feet", "", `local a = who("centaur") local b1, b2, b3 = item("boots", a), item("boots", a), item("boots", a)
local r1, r2, r3 = res(a:wear(b1)), res(a:wear(b2)), res(a:wear(b3)) return worn(b1) .. "|" .. worn(b2) .. "|" .. r3 .. "|" .. worn(b3)`,
			"foot1,foot2|foot3,foot4|false:Your foot 1 is already covered by boots.|-"},
		{"four legs", "", `local a, s = who("centaur"), who("human") local b, c = item("barding", a), item("barding", s) return res(a:wear(b)) .. "|" .. worn(b) .. "|" .. res(s:wear(c))`,
			"true:You wear barding.|leg1,leg2,leg3,leg4|false:You don't have enough legs to wear that on."},
		{"all", "", `local a = who("centaur") local h = item("hooves", a) a:wear(h) return worn(h)`, "foot1,foot2,foot3,foot4"},
		{"optional part", "", `local a, c = who("human"), who("centaur") local p, q = item("plate", a), item("plate", c) a:wear(p) c:wear(q) return worn(p) .. "|" .. worn(q)`,
			"torso1,arm1|torso1"},
		{"required part missing", "", `local s = who("snake") local m = item("sleeves", s) return res(s:wear(m))`, "false:You have no arms to wear that on."},
		{"cyborg implants", cyborgCfg, `local a = who("cyborg") local m = item("implants", a) a:wear(m) return worn(m) .. tostring(a:has_tag("synthetic"))`, "implant1,implant2true"},
	}
	for _, c := range cases {
		if got := wearRT(t, c.cfg, c.body); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// The same layering scenario for a fantasy body and a sci-fi body.
func TestWearLayers(t *testing.T) {
	scenario := `local a = who(WHO) local inner, outer = item(INNER, a), item(OUTER, a)
a:wear(inner) local r1 = res(a:wear(outer)) local r2 = res(a:unwear(inner)) local r3 = res(a:unwear(outer)) local r4 = res(a:unwear(inner))
return r1 .. "|" .. r2 .. "|" .. r3 .. "|" .. r4`
	for _, c := range []struct{ name, cfg, who, inner, outer string }{
		{"human", "", "human", "breastplate", "cloak"},
		{"cyborg", cyborgCfg, "cyborg", "suit", "plating"},
	} {
		body := strings.NewReplacer("WHO", `"`+c.who+`"`, "INNER", `"`+c.inner+`"`, "OUTER", `"`+c.outer+`"`).Replace(scenario)
		want := "true:You wear " + c.outer + ".|false:You'd have to take off " + c.outer + " first.|true:You remove " + c.outer + ".|true:You remove " + c.inner + "."
		if got := wearRT(t, c.cfg, body); got != want {
			t.Errorf("%s: got %q, want %q", c.name, got, want)
		}
	}
}

func TestWearHooks(t *testing.T) {
	logs := captureLog(t)
	cases := []struct{ name, body, want string }{
		{"can_wear false", `local a = who("human") a.can_wear = function() return false end local h = item("helm", a) return res(a:wear(h)) .. "|" .. worn(h)`,
			"false:You can't do that.|-"},
		{"can_wear reason", `local a = who("human") a.can_wear = function() return "Too big." end local h = item("helm", a) return res(a:wear(h)) .. "|" .. worn(h)`,
			"false:Too big.|-"},
		{"can_wear raises", `local a = who("human") a.can_wear = function() error("boom") end local h = item("helm", a) return res(a:wear(h)) .. "|" .. worn(h)`,
			"false:You can't do that.|-"},
		{"can_wear sees slots", `local a = who("human") local seen a.can_wear = function(_, i, s) seen = table.concat(s, ",") return true end local h = item("boots", a) a:wear(h) return seen`,
			"foot1,foot2"},
		{"hooks get copies of the slots", `local a = who("human") a.can_wear = function(_, i, s) s[1] = "zzz" s[#s + 1] = "q" return true end a.on_wear = function(_, i, s) s[1] = "evil" end local h = item("boots", a) a:wear(h) return worn(h) .. "|" .. #a:wearing()`,
			"foot1,foot2|1"},
		{"can_remove refuses", `local a = who("human") a.can_remove = function() return "Cursed." end local h = item("helm", a) a:wear(h) return res(a:unwear(h)) .. "|" .. worn(h)`,
			"false:Cursed.|head1"},
		{"on_wear raises, stays worn", `local a = who("human") a.on_wear = function() error("boom") end local h = item("helm", a) return res(a:wear(h)) .. "|" .. worn(h)`,
			"true:You wear helm.|head1"},
		{"on_remove raises, still off", `local a = who("human") a.on_remove = function() error("boom") end local h = item("helm", a) a:wear(h) return res(a:unwear(h)) .. "|" .. worn(h)`,
			"true:You remove helm.|-"},
	}
	for _, c := range cases {
		if got := wearRT(t, "", c.body); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if !strings.Contains(logs.String(), "can_wear failed") || !strings.Contains(logs.String(), "on_wear failed") {
		t.Errorf("hook failures not logged:\n%s", logs)
	}
}

// A hook that never returns ends the whole apply (the time limit cannot be caught by pcall), so
// the only promise is that `worn` is not set when can_wear never answered.
func TestWearSlowHookLeavesNothingHalfWorn(t *testing.T) {
	files := wearFiles()
	files["t/probe.lua"] = `local P = {}
function P:setup() self.a = clone_object("t/human") self.h = clone_object("t/i_helm") self.h:move(self.a)
  self.a.can_wear = function() while true do end end end
function P:slow() return tostring(self.a:wear(self.h)) end
function P:state() return self.h.worn and "worn" or "-" end
return P`
	rt, _, _ := realRT(t, files)
	p := mustClone(t, rt, "t/probe")
	if _, err := call(rt, p, "setup"); err != nil {
		t.Fatal(err)
	}
	if _, err := call(rt, p, "slow"); err == nil {
		t.Fatal("a looping can_wear did not end the apply")
	}
	if got, err := call(rt, p, "state"); err != nil || got != "-" {
		t.Errorf("after the abort: %q, %v", got, err)
	}
}

func TestWearRefusesDropAndFollowsMoves(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"drop refused", `local a = who("human") a:move(get_object("t/room")) local h = item("helm", a) a:wear(h)
local r1 = res(a:drop("helm")) a:unwear(h) local r2 = res(a:drop("helm")) return r1 .. "|" .. r2`,
			"false:Take it off first.|true:You drop helm."},
		{"move clears worn", `local a = who("human") local h = item("helm", a) a:wear(h) move_object(h, get_object("t/room"))
local before = worn(h) local ok = h:move(a) return before .. "|" .. worn(h) .. "|" .. tostring(ok)`,
			"head1|-|true"},
		{"builder on_moved cannot keep worn", `local a = who("human") local b = who("human") local h = item("helm", a) h.on_moved = function() end a:wear(h)
move_object(h, get_object("t/room")) h:move(b) return worn(h) .. "|" .. #b:wearing()`,
			"-|0"},
		{"wearing hides a worn item that left", `local a = who("human") local h = item("helm", a) a:wear(h) move_object(h, get_object("t/room")) return #a:wearing() .. "|" .. worn(h)`,
			"0|head1"},
		{"destructed wearer spills it unworn on pickup", `local r = get_object("t/room") local a = who("human") local b = who("human") a:move(r) b:move(r)
local h = item("helm", a) a:wear(h) destruct(a) local before = worn(h) local ok = h:move(b) return before .. "|" .. tostring(ok) .. "|" .. worn(h) .. "|" .. tostring(b:wear(h))`,
			"head1|true|-|true"},
	}
	for _, c := range cases {
		if got := wearRT(t, "", c.body); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestWearSpeciesChangeUnwearsWhatNoLongerFits(t *testing.T) {
	logs := captureLog(t)
	got := wearRT(t, "", `local a = who("human") local cnt = { n = 0 } a.on_remove = function() cnt.n = cnt.n + 1 end
local b, h = item("boots", a), item("helm", a) a:wear(b) a:wear(h)
a:set_species("serpentine") return worn(b) .. "|" .. worn(h) .. "|" .. cnt.n .. "|" .. tostring(environment(b) == a) .. "|" .. #a:wearing()`)
	if got != "-|head1|1|true|1" {
		t.Errorf("smaller body: %q", got)
	}
	if !strings.Contains(logs.String(), "worn state cleared") {
		t.Errorf("not logged:\n%s", logs)
	}
}

func TestWearTrustsNothingInWorn(t *testing.T) {
	logs := captureLog(t)
	got := wearRT(t, "", `local a = who("human") local h1, h2, h3, h4 = item("helm", a), item("helm", a), item("helm", a), item("breastplate", a)
h1.worn = { "nope" } h2.worn = "head1" h3.worn = { "head1" } h4.worn = { "head1" } -- h4 is a torso item
local n = #a:wearing()
local r = res(a:wear(h1))
return n .. "|" .. worn(h1) .. "|" .. worn(h2) .. "|" .. worn(h3) .. "|" .. worn(h4) .. "|" .. r`)
	if got != "1|-|-|head1|-|false:Your head is already covered by helm." {
		t.Errorf("forged worn: %q", got)
	}
	// Two items claiming one slot: the earlier one keeps it, the later is cleared.
	got = wearRT(t, "", `local a = who("human") local h1, h2 = item("helm", a), item("helm", a)
h1.worn, h2.worn = { "head1" }, { "head1" } local n = #a:wearing() return n .. "|" .. worn(h1) .. "|" .. worn(h2)`)
	if got != "1|head1|-" {
		t.Errorf("claimed twice: %q", got)
	}
	if !strings.Contains(logs.String(), "worn state cleared") {
		t.Errorf("not logged:\n%s", logs)
	}
}

func TestHooksAskAndNotify(t *testing.T) {
	got := slotsRT(t, nil, `(function() local H = load_object("lode/util/hooks")
local ok1 = H.ask({}, "m") local ok2 = H.ask({ m = function() return true end }, "m")
local ok3, why3 = H.ask({ m = function() return string.rep("x", 300) end }, "m")
local ok4, why4 = H.ask({ m = function() return 1 end }, "m")
local hit H.notify({ m = function(_, a) hit = a end }, "m", 7) H.notify({}, "m")
return tostring(ok1) .. tostring(ok2) .. tostring(ok3) .. #why3 .. tostring(ok4) .. why4 .. tostring(hit) end)()`)
	if got != "truetruefalse200falseYou can't do that.7" {
		t.Errorf("hooks: %q", got)
	}
}

func TestWearTraitSeesReload(t *testing.T) {
	rt, _, dir := realRT(t, wearFiles())
	p := mustClone(t, rt, "t/human")
	if got, _ := call(rt, p, "can_wear", p, p); got != "true" {
		t.Fatalf("before: %q", got)
	}
	write(t, dir, "lode/std/wearer.lua", `local W = {} function W:can_wear() return "patched" end return W`)
	if err := rt.Reload("lode/std/wearer"); err != nil {
		t.Fatal(err)
	}
	if got, err := call(rt, p, "can_wear", p, p); err != nil || got != "patched" {
		t.Errorf("after reloading the trait: %q, %v", got, err)
	}
}

// A seeded random walk over wear, unwear, move and set_species. After every step: each (slot,
// layer) holds at most one item, every worn item is in the wearer's pack, and a failed call
// changes nothing.
func TestWearRandomSequenceKeepsInvariants(t *testing.T) {
	for _, who := range []string{"human", "centaur", "cyborg"} {
		cfg := ""
		if who == "cyborg" {
			cfg = cyborgCfg
		}
		got := wearRT(t, cfg, `local seed = 12345
local function rnd(n) seed = (seed * 1103515245 + 12345) % 2147483648 return math.floor(seed / 65536) % n + 1 end
local a = who("`+who+`") local room = get_object("t/room")
local names = { "helm", "breastplate", "boots", "plate", "hooves", "barding" }
if "`+who+`" == "cyborg" then names = { "suit", "plating", "visor", "implants", "boots" } end
local items = {}
for i, n in ipairs(names) do items[i] = item(n, a) items[#items + 1] = item(n, a) end
local specs = { "humanoid", "quadruped", "serpentine", "avian", "centaur", "cyborg" }
local function snap() local t = {} for i, o in ipairs(items) do t[i] = worn(o) .. "@" .. tostring(environment(o) == a) end return table.concat(t, ";") end
local function check()
  local seen = {}
  for _, o in ipairs(items) do
    if o.worn then
      if environment(o) ~= a then return "worn item outside the pack" end
      local parts = load_object("lode/util/covers").parse_covers(o.covers)
      for _, id in ipairs(o.worn) do
        local layer
        for _, p in ipairs(parts) do if p.kind == id:gsub("%d+$", "") then layer = p.layer end end
        local k = id .. "/" .. tostring(layer)
        if seen[k] then return "two items on " .. k end
        seen[k] = true
      end
    end
  end
  for _, e in ipairs(a:wearing()) do if environment(e.item) ~= a then return "wearing lists a stranger" end end
end
local wears, unwears = 0, 0
for step = 1, 120 do
  local o, op, before = items[rnd(#items)], rnd(5), snap()
  local ok
  if op == 1 then ok = a:wear(o)
  elseif op == 2 then ok = a:unwear(o)
  elseif op == 3 then ok = o:move(environment(o) == a and room or a)
  elseif op == 4 then ok = a:set_species(specs[rnd(#specs)]) a:wearing()
  else ok = a:wearing() end
  if ok and op == 1 then wears = wears + 1 end
  if ok and op == 2 then unwears = unwears + 1 end
  if op <= 3 and not ok and snap() ~= before then return "step " .. step .. ": a failed call changed state: " .. before .. " -> " .. snap() end
  local bad = check()
  if bad then return "step " .. step .. ": " .. bad end
end
if wears == 0 or unwears == 0 then return "the walk never wore (" .. wears .. ") or removed (" .. unwears .. ") anything" end
return "ok"`)
		if got != "ok" {
			t.Errorf("%s: %s", who, got)
		}
	}
}
