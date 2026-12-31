package luart

import (
	"fmt"
	"strings"
	"testing"
)

// Areas and the clock a room uses (doc/lib/areas.md, doc/lib/calendar.md "Which clock a room
// uses"). They run in the world of time_daemon_test.go, so the Time daemon is the real one.

const room1 = `return room { name = "R", desc = "d" }`

func areaFiles(extra map[string]string) map[string]string {
	f := map[string]string{
		"game/config/clocks.lua": `return { default = "earth", clocks = { earth = {}, far = { rate = 2 }, near = {} },
  worlds = { outer = "near", beyond = "far" } }`,
		"game/domains/town/area.lua":    `return area { name = "Town of Ash", world = "outer", owner = "marlow", game = { danger = 2, tags = { "a" } } }`,
		"game/domains/town/sq.lua":      room1,
		"game/domains/town/own.lua":     `return room { name = "R", desc = "d", clock = "far" }`,
		"game/domains/ridge/area.lua":   `return area { world = "beyond" }`,
		"game/domains/ridge/top.lua":    room1,
		"game/domains/own/area.lua":     `return area { clock = "far" }`,
		"game/domains/own/r.lua":        room1,
		"game/domains/plain/r.lua":      room1,
		"game/domains/typo/area.lua":    `return area { wrld = "x" }`,
		"game/domains/typo/r.lua":       room1,
		"game/domains/syn/area.lua":     `return {`,
		"game/domains/syn/r.lua":        room1,
		"game/domains/notarea/area.lua": `return {}`,
		"game/domains/notarea/r.lua":    room1,
		"game/domains/ghost/area.lua":   `return area { clock = "ghots" }`,
		"game/domains/ghost/r.lua":      room1,
		"game/domains/sub/area.lua": `local A = inherit("lode/std/area")
return setmetatable({ _name = "Sub", _world = "outer" }, { __index = A })`,
		"game/domains/sub/r.lua":    room1,
		"game/domains/Bad/area.lua": `return area { name = "never read" }`,
	}
	for k, v := range extra {
		f[k] = v
	}
	return f
}

const areaHead = `local Area = load_object("lode/std/area")
local function room(p) return get_object("game/domains/" .. p) end
local function nz(v) return v == nil and "nil" or tostring(v) end
`

func areaEv(h *timeHost, body string) string {
	h.t.Helper()
	return h.ev(areaHead + body)
}

func TestAreaFields(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	cases := []struct{ name, expr, want string }{
		{"file", `local a = room("town/sq"):area() return a:name() .. "|" .. a:world() .. "|" .. a:owner() .. "|" .. nz(a:clock())`, "Town of Ash|outer|marlow|nil"},
		{"area clock", `return room("own/r"):area():clock()`, "far"},
		{"no file", `local a = room("plain/r"):area() return a:name() .. "|" .. nz(a:world()) .. "|" .. nz(a:owner()) .. "|" .. nz(a:clock())`, "plain|nil|nil|nil"},
		{"no file game", `local g = room("plain/r"):area():game() return next(g) == nil and "empty" or "full"`, "empty"},
		{"outside domains", `local a = Area.of("lode/examples/start/square") return "[" .. a:name() .. "]" .. nz(a:world())`, "[]nil"},
		{"directly in domains", `return "[" .. Area.of("game/domains/x"):name() .. "]"`, "[]"},
		{"void", `return get_object("lode/std/void"):area():name() .. "|" .. nz(get_object("lode/std/void"):area():world())`, "|nil"},
		{"bad directory name", `return Area.of("game/domains/Bad/r"):name()`, "Bad"},
		{"long directory name", `return #Area.of("game/domains/" .. ("a"):rep(33) .. "/r"):name()`, "33"},
		{"game", `return room("town/sq"):area():game().danger`, "2"},
		{"subclass", `local a = room("sub/r"):area() return a:name() .. a:world() .. nz(a:owner())`, "Subouternil"},
		{"same area object for every room of a directory", `return tostring(room("town/sq"):area() == room("town/own"):area())`, "true"},
		{"is an area", `return tostring(room("own/r"):area().is_area)`, "true"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := areaEv(h, c.expr); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestAreaGameIsACopy(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	got := areaEv(h, `local a = room("town/sq"):area()
local g1, g2 = a:game(), a:game()
g1.danger = 9
g1.tags[1] = "z"
g1.extra = true
return tostring(g1 ~= g2) .. a:game().danger .. a:game().tags[1] .. nz(a:game().extra) .. tostring(g2.tags ~= a:game().tags)`)
	if got != "true2aniltrue" {
		t.Errorf("got %q", got)
	}
}

func TestAreaFileRejections(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"unknown field", `area { wrld = "x" }`, "area.wrld: unknown field (did you mean 'world'?)"},
		{"far field", `area { zzzzzzzz = 1 }`, "area.zzzzzzzz: unknown field"},
		{"not a table", `area("x")`, "expected a table of fields"},
		{"name not string", `area { name = 3 }`, "area.name: expected a string"},
		{"name empty", `area { name = "" }`, "area.name: expected 1 to 40 printable characters"},
		{"name 41", `area { name = ("n"):rep(41) }`, "area.name: expected 1 to 40"},
		{"name 40 fine", `area { name = ("n"):rep(40) }`, "OK"},
		{"name control", `area { name = "a\nb" }`, "area.name: expected 1 to 40 printable"},
		{"world upper", `area { world = "Outer" }`, "area.world: expected a lower case word"},
		{"world digit first", `area { world = "1x" }`, "area.world: expected a lower case word"},
		{"world 33", `area { world = "a" .. ("b"):rep(32) }`, "area.world: expected a lower case word"},
		{"world 32 fine", `area { world = "a" .. ("b"):rep(31) }`, "OK"},
		{"world number", `area { world = 5 }`, "area.world: expected a string"},
		{"owner bad", `area { owner = "Bob Smith" }`, "area.owner: expected a lower case word"},
		{"clock bad name", `area { clock = "Far" }`, "area.clock: expected a lower case word"},
		{"clock unknown with hint", `area { clock = "fra" }`, "area.clock: unknown clock 'fra' (did you mean 'far'?)"},
		{"clock unknown no hint", `area { clock = "zzzzzzzzz" }`, "area.clock: unknown clock 'zzzzzzzzz'"},
		{"clock known", `area { clock = "near" }`, "OK"},
		{"game function", `area { game = { f = function() end } }`, "area.game: holds a function"},
		{"game object", `area { game = { o = setmetatable({}, {}) } }`, "area.game: holds an object"},
		{"game deep", `area { game = { a = { b = { c = { d = { e = 1 } } } } } }`, "area.game: is nested deeper than 4"},
		{"game wide", `local g = {} for i = 1, 65 do g["k" .. i] = i end return area { game = g }`, "area.game: has more than 64 entries"},
		{"game ok", `area { game = { a = { b = { c = { d = 1 } } } } }`, "OK"},
		{"empty ok", `area { }`, "OK"},
		{"room clock bad", `room { name = "r", desc = "d", clock = "Far" }`, "room.clock: expected a lower case word"},
		{"room clock hint", `room { name = "r", desc = "d", clock = "nera" }`, "room.clock: unknown clock 'nera' (did you mean 'near'?)"},
		{"room clock number", `room { name = "r", desc = "d", clock = 1 }`, "room.clock: expected a string"},
		{"room clock ok", `room { name = "r", desc = "d", clock = "far" }`, "OK"},
	}
	files := areaFiles(nil)
	for i, c := range cases {
		src := c.src
		if !strings.Contains(src, "return") {
			src = "return " + src
		}
		files[fmt.Sprintf("game/domains/e/f%d.lua", i)] = src
	}
	h := newTime(t, files, nil, nil)
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := h.ev(fmt.Sprintf(`local ok, err = pcall(load_object, "game/domains/e/f%d") return ok and "OK" or tostring(err)`, i))
			if c.want == "OK" && got != "OK" || c.want != "OK" && !strings.Contains(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
			if c.want != "OK" && !strings.Contains(got, fmt.Sprintf("game/domains/e/f%d.lua: ", i)) {
				t.Errorf("the message does not name the file: %q", got)
			}
		})
	}
}

func TestAreaBrokenFileLogsOnceAndFallsBack(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	for _, dir := range []string{"typo", "syn", "notarea", "ghost"} {
		for range 3 {
			got := areaEv(h, fmt.Sprintf(`local a = room("%s/r"):area() return a:name() .. "|" .. nz(a:world()) .. "|" .. room("%s/r"):clock()`, dir, dir))
			if want := dir + "|nil|earth"; got != want {
				t.Errorf("%s: got %q, want %q", dir, got, want)
			}
		}
		if n := h.logged("game/domains/" + dir + "/area.lua"); n != 1 {
			t.Errorf("%s: logged %d times, want once: %q", dir, n, h.sink.lines)
		}
	}
	if h.logged("does not return area { }") != 1 {
		t.Errorf("a plain table was not reported: %q", h.sink.lines)
	}
	h.wantMetric("time_area_loads/broken", 4)
	h.wantMetric("time_config_errors/area", 4)

	// Fixed: the next lookup reads it again and says so.
	write(t, h.dir, "game/domains/typo/area.lua", `return area { name = "Fixed" }`)
	if got := areaEv(h, `return room("typo/r"):area():name()`); got != "Fixed" {
		t.Errorf("after the fix: %q", got)
	}
	h.wantMetric("time_area_loads/ok", 1)
}

func TestAreaDefaultAndLoadCounts(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	for range 4 {
		areaEv(h, `room("plain/r"):area() room("town/sq"):area() return ""`)
	}
	h.wantMetric("time_area_loads/default", 1) // once per directory, not per lookup
	h.wantMetric("time_area_loads/ok", 1)
	h.wantMetric("time_area_loads/broken", 0)
	if n := len(h.sink.lines); n != 0 {
		t.Errorf("log lines for good areas: %q", h.sink.lines)
	}
}

func TestAreaUpdateReloads(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	if got := areaEv(h, `return room("town/sq"):area():name()`); got != "Town of Ash" {
		t.Fatal(got)
	}
	write(t, h.dir, "game/domains/town/area.lua", `return area { name = "Ash Reborn", world = "beyond" }`)
	areaEv(h, `update("game/domains/town/area") return ""`)
	if got := areaEv(h, `local a = room("town/sq"):area() return a:name() .. "|" .. a:world() .. "|" .. nz(a:owner()) .. "|" .. room("town/sq"):clock()`); got != "Ash Reborn|beyond|nil|far" {
		t.Errorf("after update: %q", got)
	}
	// An area file that appears later is found, with no restart.
	write(t, h.dir, "game/domains/plain/area.lua", `return area { name = "Now" }`)
	if got := areaEv(h, `return room("plain/r"):area():name()`); got != "Now" {
		t.Errorf("new file: %q", got)
	}
}

func TestRoomClockLookupOrder(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	cases := []struct{ name, expr, want string }{
		{"1 room over area and world", `room("town/own"):clock()`, "far"},
		{"2 area over world", `room("own/r"):clock()`, "far"},
		{"3 world", `room("town/sq"):clock()`, "near"},
		{"3 another world", `room("ridge/top"):clock()`, "far"},
		{"3 subclass area", `room("sub/r"):clock()`, "near"},
		{"4 default, area with no world", `room("plain/r"):clock()`, "earth"},
		{"4 default outside domains", `get_object("lode/std/void"):clock()`, "earth"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := areaEv(h, "return "+c.expr); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	// Two areas in two worlds give two clocks (the acceptance case), and the clocks really differ.
	h.advance(0)
	if a, b := h.at(areaEv(h, `return room("town/sq"):clock()`)), h.at(areaEv(h, `return room("ridge/top"):clock()`)); a == 0 || b == 0 {
		t.Errorf("clock times %d %d", a, b)
	}
	if h.logged("does not exist") != 0 {
		t.Errorf("a good lookup was logged: %q", h.sink.lines)
	}
	h.wantMetric("time_fallbacks/clock", 0)
}

func TestRoomClockWorldMapsToMissingClockIsDropped(t *testing.T) {
	files := areaFiles(map[string]string{"game/config/clocks.lua": `return { clocks = { far = {} }, worlds = { outer = "gone" } }`})
	h := newTime(t, files, nil, nil)
	// The daemon dropped the world entry (and said so), so the room uses the default: main.
	if got := areaEv(h, `return room("town/sq"):clock()`); got != "main" {
		t.Errorf("got %q", got)
	}
}

func TestRoomClockUnknownNameFallsBackAndLogsOnce(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	if got := areaEv(h, `return room("own/r"):clock() .. room("town/own"):clock()`); got != "farfar" {
		t.Fatal(got)
	}
	// The registry loses "far" after the files loaded: both names are now unknown.
	write(t, h.dir, "game/config/clocks.lua", `return { default = "earth", clocks = { earth = {}, near = {} }, worlds = { outer = "near" } }`)
	areaEv(h, `update("game/config/clocks") return ""`)
	h.ev(`T:reload() return ""`)
	cases := []struct{ name, expr, want string }{
		{"room name unknown, area world used", `room("town/own"):clock()`, "near"},
		{"area name unknown, default used", `room("own/r"):clock()`, "earth"},
	}
	for range 3 {
		for _, c := range cases {
			if got := areaEv(h, "return "+c.expr); got != c.want {
				t.Errorf("%s: got %q, want %q", c.name, got, c.want)
			}
		}
	}
	h.wantMetric("time_fallbacks/clock", 6) // every lookup counts
	for _, sub := range []string{"game/domains/town/own", "area 'own'"} {
		if n := h.logged(sub); n != 1 {
			t.Errorf("%q logged %d times, want once: %q", sub, n, h.sink.lines)
		}
	}
	if h.logged("the clock 'far', which does not exist") != 2 {
		t.Errorf("log: %q", h.sink.lines)
	}
}

func TestLivingAreaAndClock(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	got := areaEv(h, `local n = clone_object("lode/std/npc")
local void = n:area():name() .. "|" .. n:clock()
move_object(n, room("town/sq"))
local at = n:area():name() .. "|" .. n:clock()
move_object(n, room("own/r"))
return void .. ";" .. at .. ";" .. n:clock() .. ";" .. room("town/sq"):area():name()`)
	if want := "|earth;Town of Ash|near;far;Town of Ash"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// An environment that is not a room (a bag) gives the defaults, and nothing raises.
	got = areaEv(h, `local n, bag = clone_object("lode/std/npc"), clone_object("lode/std/item")
move_object(n, bag)
return "[" .. n:area():name() .. "]" .. n:clock()`)
	if got != "[]earth" {
		t.Errorf("in an item: %q", got)
	}
}

func TestRoomClockWithoutTimeDaemon(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	got := areaEv(h, `local f = find_object
find_object = function(p) if p == "lode/daemons/clocks" then return nil end return f(p) end
local ok, v = pcall(function() return room("town/sq"):clock() end)
find_object = f
return tostring(ok) .. v`)
	if got != "truemain" {
		t.Errorf("got %q", got)
	}
}

// Builder code can find the clock view but cannot reach the Time daemon, so it cannot change a clock.
func TestBuilderCannotReachTimeDaemon(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	got := areaEv(h, `local T = find_object("lode/daemons/time")
local V = find_object("lode/daemons/clocks")
V:attach({})
return tostring(T) .. "|" .. tostring(V:has("main")) .. "|" .. tostring(V.time) .. "|" .. tostring(V.T)`)
	if got != "nil|true|nil|nil" {
		t.Errorf("got %q", got)
	}
	if got := h.ev("return tostring(T:pause('main', 'carol'))"); got != "true" {
		t.Errorf("the master's daemon was changed by the view call: %q", got)
	}
}

// Past 64 distinct texts the area log goes quiet instead of logging every lookup.
func TestRoomClockLogIsCapped(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	before := len(h.sink.lines)
	areaEv(h, `local A = load_object("lode/std/area")
for i = 1, 200 do A.resolve_clock("nope" .. i, A.default("x"), "r") end
for i = 1, 200 do A.resolve_clock("nope" .. i, A.default("x"), "r") end
return 1`)
	if n := len(h.sink.lines) - before; n > 64 {
		t.Errorf("%d log lines for 400 lookups, want at most 64", n)
	}
}

// A file in a directory whose name is not allowed is never read: say so once, and count it.
func TestAreaIgnoredFileIsReportedOnce(t *testing.T) {
	h := newTime(t, areaFiles(nil), nil, nil)
	for range 3 {
		areaEv(h, `return Area.of("game/domains/Bad/r"):name()`)
	}
	if n := h.logged("game/domains/Bad/area.lua: the directory name must be"); n != 1 {
		t.Errorf("logged %d times: %q", n, h.sink.lines)
	}
	h.wantMetric("time_area_loads/default", 1)
	h.wantMetric("time_config_errors/area", 1)
	// No file in a badly named directory: nothing to report.
	areaEv(h, `return Area.of("game/domains/Other/r"):name()`)
	h.wantMetric("time_config_errors/area", 1)
}
