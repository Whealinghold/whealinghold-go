package luart

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"
)

// WearLaw: the real wearing trait (lode/std/wearer.lua, with living.lua, object.lua and
// hooks.lua) with a fixed cast: a wearer, a second creature, a room, five bodies (none, human-like,
// four-legged, snake-like, and a 27-slot body) and 20 items (single and multi-part covers, layers,
// *all, optional parts). Random actions: wear, unwear, move an item to the pack, the floor or the
// other creature, change the species, refresh_body, set a hook answer (true, false, a reason, an
// error, a hook that edits its slot list), forge item.worn (an unknown id, not a list, empty, a
// claim that fits, a copy of another item's claim, 600 ids), a hook that never returns (once per
// run: the apply is cut off), and destruct the wearer. An independent Go model of occupancy
// (slots_law_helpers_test.go: first free slot in body order, all or nothing, the layer rule, what
// a scan keeps) is compared with the lib after every step: location and claim of every item,
// wearing() and the hook calls. Also: a (slot, layer) holds at most one item, every item wearing()
// lists is in the wearer's pack, a failed wear, remove or move changes nothing, a worn item cannot
// be moved out, a hook that edits its slot list changes nothing.
type WearLaw struct {
	t     *testing.T
	rt    *Runtime
	stats map[string]int
	bad   string

	p     *lua.LTable
	m     *wmodel
	loc   []int // 0 pack, 1 floor, 2 other creature
	dead  bool
	modes [4]int // can_wear, on_wear, can_remove, on_remove
	cnt   [4]int
	slow  int  // hooks cut off so far in this run
	stale bool // a forged claim has not been looked at yet: do not scan to find out the state
}

const (
	hCanWear = iota
	hOnWear
	hCanRemove
	hOnRemove
)

var hookNames = [4]string{"can_wear", "on_wear", "can_remove", "on_remove"}
var hookModeCount = [4]int{6, 4, 5, 3} // including 0, the default

var wearCast = []struct {
	name   string
	covers []string
}{
	{"helm", []string{"head"}}, {"helm2", []string{"head"}}, {"cap", []string{"head@outer"}}, {"undercap", []string{"head@under"}},
	{"suit", []string{"torso"}}, {"cloak", []string{"torso@outer"}}, {"vest", []string{"torso@under"}},
	{"boots", []string{"foot*2"}}, {"socks", []string{"foot@under*all"}}, {"gloves", []string{"hand*2", "finger@under*all?"}},
	{"barding", []string{"leg*4"}}, {"hooves", []string{"foot*all"}}, {"plate", []string{"torso", "arm?"}}, {"sleeves", []string{"arm*2"}},
	{"wings", []string{"wing*all"}}, {"tailguard", []string{"tail?", "torso@under"}}, {"crown", []string{"head@outer*2", "neck?"}},
	{"mantle", []string{"torso@under", "shoulder?"}}, {"harness", []string{"torso@outer", "leg*2", "tail?"}}, {"mitts", []string{"hand@outer*all"}},
}

var wearBodies = []struct {
	slots []slot
	lua   string
}{
	{nil, "false"},
	{mkBody(shippedBodies["humanoid"]...), `"humanoid"`},
	{mkBody(shippedBodies["quadruped"]...), `"quadruped"`},
	{mkBody(shippedBodies["serpentine"]...), `"serpentine"`},
	{mkBody(kc{"head", 2}, kc{"torso", 1}, kc{"arm", 4}, kc{"hand", 4}, kc{"finger", 10}, kc{"leg", 2}, kc{"foot", 2}, kc{"wing", 2}),
		`{ body = { "head*2", "torso", "arm*4", "hand*4", "finger*10", "leg*2", "foot*2", "wing*2" } }`},
}

func wearLawFiles() map[string]string {
	files := map[string]string{
		"t/wwearer.lua": `return npc { name = "Wearer", desc = "x" }`,
		"t/wroom.lua":   `return room { name = "Room", desc = "A room." }`,
	}
	var names, bodies []string
	for _, c := range wearCast {
		q := make([]string, len(c.covers))
		for i, s := range c.covers {
			q[i] = strconv.Quote(s)
		}
		files["t/wi_"+c.name+".lua"] = `return item { name = "` + c.name + `", desc = "x", covers = { ` + strings.Join(q, ", ") + ` } }`
		names = append(names, strconv.Quote(c.name))
	}
	for _, b := range wearBodies {
		bodies = append(bodies, b.lua)
	}
	files["t/wprobe.lua"] = `local NAMES = { ` + strings.Join(names, ", ") + ` }
local BODIES = { ` + strings.Join(bodies, ", ") + ` }
local MODES = {
  can_wear = { "true", "false", "reason", "error", "mutate" }, can_remove = { "true", "false", "reason", "error" },
  on_wear = { "ok", "error", "mutate" }, on_remove = { "ok", "error" },
}
local P = {}
function P:setup()
  self.room = get_object("t/wroom")
  self.w, self.v = clone_object("t/wwearer"), clone_object("t/wwearer")
  self.w:move(self.room) self.v:move(self.room)
  self.items = {}
  for i, n in ipairs(NAMES) do self.items[i] = clone_object("t/wi_" .. n) end
  self.cnt = { can_wear = 0, on_wear = 0, can_remove = 0, on_remove = 0 }
end
function P:cleanup()
  for _, o in ipairs(self.items) do if objectp(o) then destruct(o) end end
  if objectp(self.w) then destruct(self.w) end
  if objectp(self.v) then destruct(self.v) end
end
local function ok(b) return b and "1" or "0" end
function P:mv(i, d)
  local dest = d == 0 and self.w or d == 1 and self.room or self.v
  return ok(self.items[i]:move(dest))
end
function P:wear(i) return ok(self.w:wear(self.items[i])) end
function P:unwear(i) return ok(self.w:unwear(self.items[i])) end
function P:species(k)
  local b = BODIES[k]
  if b == false then b = nil end
  self.w:set_species(b)
end
function P:refresh() self.w:refresh_body() end
function P:hook(which, mode)
  local cnt = self.cnt
  if mode == 0 then self.w[which] = nil return end
  local kind = MODES[which][mode]
  self.w[which] = function(_, _, slots)
    cnt[which] = cnt[which] + 1
    if kind == "mutate" then
      if slots then slots[1] = "zzz" slots[#slots + 1] = "q" end
      return true
    end
    if kind == "error" then error("boom") end
    if kind == "false" then return false end
    if kind == "reason" then return "no" end
    return true
  end
end
-- A hook that never returns, then the attempt that reaches it.
function P:stuck(which, i)
  local cnt = self.cnt
  self.w[which] = function() cnt[which] = cnt[which] + 1 while true do end end
  if which == "can_wear" or which == "on_wear" then return ok(self.w:wear(self.items[i])) end
  return ok(self.w:unwear(self.items[i]))
end
function P:forge(i, value) self.items[i].worn = value end
function P:kill() destruct(self.w) end
function P:dump()
  local w, live = self.w, objectp(self.w)
  local ents = live and w:wearing() or {}
  local idx = {}
  for i, o in ipairs(self.items) do idx[o] = i end
  local rows = {}
  for i, o in ipairs(self.items) do
    local e = environment(o)
    local loc = "?"
    if e == nil then loc = "nowhere"
    elseif live and e == w then loc = "pack"
    elseif e == self.room then loc = "floor"
    elseif e == self.v then loc = "v" end
    local x = o.worn
    rows[#rows + 1] = i .. "=" .. loc .. ":" .. (x == nil and "-" or type(x) == "table" and ("L:" .. table.concat(x, ",")) or "T:x")
  end
  local out = {}
  for _, e in ipairs(ents) do
    local cv, ids = {}, {}
    for j, c in ipairs(e.cover) do cv[j] = c.id .. "@" .. c.layer ids[j] = c.id end
    if table.concat(e.slots, ",") ~= table.concat(ids, ",") then return "BAD: slots and cover differ" end
    out[#out + 1] = idx[e.item] .. ":" .. table.concat(cv, ",")
  end
  local c = self.cnt
  return table.concat(rows, ";") .. "|" .. table.concat(out, ";") .. "|" .. c.can_wear .. "," .. c.on_wear .. "," .. c.can_remove .. "," .. c.on_remove
end
return P`
	return files
}

func (l *WearLaw) Runs() int       { return 50 }
func (l *WearLaw) MaxActions() int { return 60 }

func (l *WearLaw) Given() error {
	l.bad, l.dead, l.modes, l.cnt, l.slow = "", false, [4]int{}, [4]int{}, 0
	l.p = mustClone(l.t, l.rt, "t/wprobe")
	if _, err := call(l.rt, l.p, "setup"); err != nil {
		return err
	}
	l.m = &wmodel{}
	for _, c := range wearCast {
		l.m.items = append(l.m.items, &witem{name: c.name, parts: mustParse(c.covers...)})
	}
	l.loc = make([]int, len(wearCast))
	for i := range wearCast { // the first 12 are carried, the rest lie on the floor
		d := 1
		if i < 12 {
			d = 0
		}
		l.loc[i] = -1
		l.move(i, d)
		l.lua("mv", lua.LNumber(i+1), lua.LNumber(d))
	}
	l.lua("species", lua.LNumber(2)) // a human-like body to begin with
	l.m.body = wearBodies[1].slots
	l.verify("setup")
	return nil
}

func (l *WearLaw) AfterRun() error {
	_, err := call(l.rt, l.p, "cleanup")
	return err
}

func (l *WearLaw) fail(msg string) {
	if l.bad == "" {
		l.bad = msg
	}
}

func (l *WearLaw) tally(key string) { l.stats[key]++ }

func (l *WearLaw) lua(fn string, args ...lua.LValue) string {
	out, err := call(l.rt, l.p, fn, args...)
	if err != nil {
		l.fail(fmt.Sprintf("%s raised: %v", fn, err))
	}
	return out
}

// ---- the actions: a call on the lib, then the same step on the model ----

func (l *WearLaw) countHook(which int) {
	if l.modes[which] != 0 {
		l.cnt[which]++
	}
}

// answer says what hook `which` answers: true to allow. The default of can_remove is the layer rule.
func (l *WearLaw) answer(which, idx int) bool {
	switch which {
	case hCanWear:
		return l.modes[which] == 0 || l.modes[which] == 1 || l.modes[which] == 5
	case hCanRemove:
		if l.modes[which] == 0 {
			return l.m.removable(idx)
		}
		return l.modes[which] == 1
	}
	return true
}

// stuckAt: -1 for no hook that never returns, else the hook (can_wear, on_wear, can_remove, on_remove).
func (l *WearLaw) wear(i, stuckAt int) (ok, cut bool) {
	if l.dead || l.loc[i] != 0 {
		return false, false
	}
	l.m.scan(false)
	it := l.m.items[i]
	if it.raw.kind != 0 {
		return false, false
	}
	ids, planned := l.m.plan(i)
	if !planned {
		l.tally("wear:no room")
		return false, false
	}
	if stuckAt == hCanWear {
		l.cnt[hCanWear]++
		return false, true
	}
	l.countHook(hCanWear)
	if !l.answer(hCanWear, i) {
		l.tally("wear:refused by hook")
		return false, false
	}
	it.raw = rawList(ids...)
	if stuckAt == hOnWear {
		l.cnt[hOnWear]++
		return true, true
	}
	l.countHook(hOnWear)
	l.tally("wear:ok")
	return true, false
}

func (l *WearLaw) unwear(i, stuckAt int) (ok, cut bool) {
	if l.dead || l.loc[i] != 0 {
		return false, false
	}
	l.m.scan(false)
	it := l.m.items[i]
	if it.raw.kind == 0 {
		return false, false
	}
	if stuckAt == hCanRemove {
		l.cnt[hCanRemove]++
		return false, true
	}
	l.countHook(hCanRemove)
	if !l.answer(hCanRemove, i) {
		l.tally("unwear:refused")
		return false, false
	}
	it.raw = raw{}
	if stuckAt == hOnRemove {
		l.cnt[hOnRemove]++
		return true, true
	}
	l.countHook(hOnRemove)
	l.tally("unwear:ok")
	return true, false
}

// move puts item i in the pack (0), on the floor (1) or with the other creature (2).
func (l *WearLaw) move(i, d int) bool {
	if l.loc[i] == d {
		return true
	}
	if l.loc[i] == 0 {
		l.m.scan(false)
		if l.m.items[i].raw.kind != 0 {
			l.tally("move:worn item kept")
			return false
		}
		l.m.dropFromPack(i)
	}
	l.loc[i] = d
	l.m.items[i].raw = raw{}
	if d == 0 {
		l.m.pack = append(l.m.pack, i)
	}
	return true
}

func (l *WearLaw) refresh() {
	l.m.cleared = nil
	l.m.scan(true)
	for range l.m.cleared {
		l.countHook(hOnRemove)
	}
	if len(l.m.cleared) > 0 {
		l.tally("refresh:cleared")
	}
	l.m.cleared = nil
}

func (l *WearLaw) doMove(i, d int) {
	if l.bad != "" || (l.dead && d == 0) {
		return
	}
	pre, worn := "", false
	if !l.stale { // reading the state scans, so not while a forged claim waits for the move to find it
		pre = l.state()
		for _, e := range l.entries(pre) {
			worn = worn || e == i
		}
	}
	wantOK := l.move(i, d)
	got := l.lua("mv", lua.LNumber(i+1), lua.LNumber(d)) == "1"
	if got != wantOK {
		l.fail(fmt.Sprintf("move %s to %d: lib says %v, model %v", wearCast[i].name, d, got, wantOK))
		return
	}
	if worn && l.loc[i] != 0 && got {
		l.fail("a worn item was moved out of the pack")
		return
	}
	if !got && pre != "" && l.rows(l.state()) != l.rows(pre) {
		l.fail("a refused move changed the state")
		return
	}
	l.verify(fmt.Sprintf("move %s %d", wearCast[i].name, d))
}

func (l *WearLaw) doAttempt(fn string, i int, stuckAt int) {
	if l.bad != "" || l.dead {
		return
	}
	pre := ""
	if !l.stale {
		pre = l.state()
	}
	var want, cut bool
	if fn == "wear" {
		want, cut = l.wear(i, stuckAt)
	} else {
		want, cut = l.unwear(i, stuckAt)
	}
	var got string
	var err error
	if stuckAt >= 0 {
		got, err = call(l.rt, l.p, "stuck", lua.LString(hookNames[stuckAt]), lua.LNumber(i+1))
		l.lua("hook", lua.LString(hookNames[stuckAt]), lua.LNumber(l.modes[stuckAt])) // put the old hook back
	} else {
		got, err = call(l.rt, l.p, fn, lua.LNumber(i+1))
	}
	switch {
	case cut:
		if err == nil {
			l.fail(fmt.Sprintf("%s %s: a hook that never returns did not end the apply (%q)", fn, wearCast[i].name, got))
			return
		}
		l.tally("slow:cut off")
	case err != nil:
		l.fail(fmt.Sprintf("%s %s raised: %v", fn, wearCast[i].name, err))
		return
	case (got == "1") != want:
		l.fail(fmt.Sprintf("%s %s: lib says %q, model %v", fn, wearCast[i].name, got, want))
		return
	case !want && pre != "" && l.rows(l.state()) != l.rows(pre):
		l.fail(fmt.Sprintf("a refused %s of %s changed the state", fn, wearCast[i].name))
		return
	}
	l.verify(fmt.Sprintf("%s %s", fn, wearCast[i].name))
}

func (l *WearLaw) doSpecies(k int) {
	if l.bad != "" || l.dead {
		return
	}
	l.lua("species", lua.LNumber(k+1))
	l.m.body = wearBodies[k].slots
	l.refresh()
	l.verify(fmt.Sprintf("species %d", k))
}

func (l *WearLaw) doRefresh() {
	if l.bad != "" || l.dead {
		return
	}
	l.lua("refresh")
	l.refresh()
	l.verify("refresh")
}

func (l *WearLaw) doHook(which, mode int) {
	if l.bad != "" || l.dead {
		return
	}
	mode %= hookModeCount[which]
	l.lua("hook", lua.LString(hookNames[which]), lua.LNumber(mode))
	l.modes[which] = mode
	l.verify("hook")
}

var forgePool = [][]string{{"nope"}, nil, {}, {"head1"}, {"torso1"}, {"foot1", "foot2"}, {"torso1", "arm1"}, {"leg1", "leg2", "leg3", "leg4"}, nil, nil}

// forge writes item.worn by hand: the lib and the model. It does not look at the result.
func (l *WearLaw) forge(i, kind, other int) bool {
	if l.bad != "" || l.loc[i] == 2 {
		return false
	}
	var r raw
	var v lua.LValue
	switch kind {
	case 1:
		r, v = raw{kind: 2}, lua.LString("head1")
	case 8:
		if src := l.m.items[other].raw; src.kind == 1 {
			r = rawList(src.ids...)
		} else {
			r = rawList("head1")
		}
		v = luaList(l.rt.L, r.ids)
	case 9:
		ids := make([]string, 600)
		for j := range ids {
			ids[j] = "head1"
		}
		r, v = rawList(ids...), luaList(l.rt.L, ids)
	default:
		r, v = rawList(forgePool[kind]...), luaList(l.rt.L, forgePool[kind])
	}
	l.lua("forge", lua.LNumber(i+1), v)
	l.m.items[i].raw = r
	return true
}

func (l *WearLaw) doForge(i, kind, other int) {
	if l.forge(i, kind, other) {
		l.verify("forge")
	}
}

// doForgeThen forges a claim and, before anything looks at it, asks the lib to wear, remove or move
// an item or to refresh the body: each of these must find the claim itself.
func (l *WearLaw) doForgeThen(i, kind, other, op, j int) {
	if !l.forge(i, kind, other) {
		return
	}
	l.stale = true
	defer func() { l.stale = false }()
	if j%2 == 0 {
		j = i // half of the time the claim is on the item that is asked about
	}
	switch op {
	case 0:
		l.doAttempt("wear", j, -1)
	case 1:
		l.doAttempt("unwear", j, -1)
	case 2:
		l.doMove(j, 1)
	case 3:
		l.doMove(j, 2)
	default:
		l.doRefresh()
	}
}

func (l *WearLaw) doKill() {
	if l.bad != "" || l.dead {
		return
	}
	l.lua("kill")
	l.dead = true
	for _, i := range l.m.pack {
		l.loc[i] = 1
	}
	l.m.pack = nil
	l.tally("kill")
	l.verify("kill")
}

// ---- checking ----

// state is the lib's dump: rows | wearing | hook counters.
func (l *WearLaw) state() string { return l.lua("dump") }

func (l *WearLaw) rows(s string) string { return strings.SplitN(s, "|", 3)[0] }

// entries lists the items that a dump's wearing part names.
func (l *WearLaw) entries(s string) []int {
	var out []int
	parts := strings.SplitN(s, "|", 3)
	if len(parts) < 2 || parts[1] == "" {
		return nil
	}
	for _, e := range strings.Split(parts[1], ";") {
		n, _ := strconv.Atoi(strings.SplitN(e, ":", 2)[0])
		out = append(out, n-1)
	}
	return out
}

func (l *WearLaw) expected() string {
	var rows, ents []string
	if !l.dead {
		entries, _ := l.m.scan(false) // the lib's dump calls wearing() first, which scans, so the model does too
		for _, e := range entries {
			var cv []string
			for _, c := range e.cover {
				cv = append(cv, c.id+"@"+c.layer)
			}
			ents = append(ents, fmt.Sprintf("%d:%s", e.item+1, strings.Join(cv, ",")))
		}
	}
	locName := []string{"pack", "floor", "v"}
	for i, it := range l.m.items {
		rows = append(rows, fmt.Sprintf("%d=%s:%s", i+1, locName[l.loc[i]], it.raw))
	}
	return fmt.Sprintf("%s|%s|%d,%d,%d,%d", strings.Join(rows, ";"), strings.Join(ents, ";"), l.cnt[0], l.cnt[1], l.cnt[2], l.cnt[3])
}

func (l *WearLaw) verify(step string) {
	if l.bad != "" {
		return
	}
	got, want := l.state(), l.expected()
	if got != want {
		l.fail(fmt.Sprintf("after %s:\n got  %s\n want %s", step, got, want))
		return
	}
	// The rules, read from the lib's own answer.
	seen := map[string]bool{}
	for _, e := range strings.Split(strings.SplitN(got, "|", 3)[1], ";") {
		if e == "" {
			continue
		}
		n, cells, _ := strings.Cut(e, ":")
		idx, _ := strconv.Atoi(n)
		if l.loc[idx-1] != 0 {
			l.fail(fmt.Sprintf("after %s: wearing() lists %s, which is not in the pack", step, wearCast[idx-1].name))
			return
		}
		for _, cell := range strings.Split(cells, ",") {
			if seen[cell] {
				l.fail(fmt.Sprintf("after %s: %s is covered twice", step, cell))
				return
			}
			seen[cell] = true
		}
	}
}

func (l *WearLaw) Actions() []lexlegis.ActionDef {
	item, d := gen.Int(0, len(wearCast)-1), gen.Int(0, 2)
	return []lexlegis.ActionDef{
		lexlegis.Action("wear", lexlegis.Inputs{lexlegis.In("item", item)}, func(i int) { l.doAttempt("wear", i, -1) }),
		lexlegis.Action("unwear", lexlegis.Inputs{lexlegis.In("item", item)}, func(i int) { l.doAttempt("unwear", i, -1) }),
		lexlegis.Action("move", lexlegis.Inputs{lexlegis.In("item", item), lexlegis.In("to", d)}, l.doMove),
		lexlegis.Action("species", lexlegis.Inputs{lexlegis.In("body", gen.Int(0, len(wearBodies)-1))}, l.doSpecies),
		lexlegis.Action("refresh", lexlegis.Inputs{}, l.doRefresh),
		lexlegis.Action("hook", lexlegis.Inputs{lexlegis.In("which", gen.Int(0, 3)), lexlegis.In("mode", gen.Int(0, 5))}, l.doHook),
		lexlegis.Action("forge", lexlegis.Inputs{lexlegis.In("item", item), lexlegis.In("kind", gen.Int(0, 9)), lexlegis.In("other", item)}, l.doForge),
		lexlegis.Action("forge then", lexlegis.Inputs{lexlegis.In("item", item), lexlegis.In("kind", gen.Int(0, 9)), lexlegis.In("other", item),
			lexlegis.In("op", gen.Int(0, 4)), lexlegis.In("target", item)}, l.doForgeThen),
		// A hook that never returns ends the apply. Costly (the time limit), so once a run.
		lexlegis.Action("stuck", lexlegis.Inputs{lexlegis.In("hook", gen.Int(0, 3)), lexlegis.In("item", item)}, func(h, i int) {
			if l.slow++; l.slow == 1 {
				fn := "wear"
				if h >= hCanRemove {
					fn = "unwear"
				}
				l.doAttempt(fn, i, h)
			}
		}),
		lexlegis.Action("destruct", lexlegis.Inputs{lexlegis.In("gate", gen.Int(0, 99))}, func(g int) {
			if g == 0 {
				l.doKill()
			}
		}),
	}
}

func (l *WearLaw) Check(c *lexlegis.C) { c.Verify(l.bad == "", "%s", l.bad) }

func newWearLawRT(t *testing.T) *Runtime {
	rt, _, _ := realRT(t, wearLawFiles())
	rt.timeout = 150 * time.Millisecond // a hook that never returns is cut off at this
	return rt
}

func TestWearLaw(t *testing.T) {
	discardLog(t)
	rt := newWearLawRT(t)
	stats := map[string]int{}
	lexlegis.Run(t, func() *WearLaw { return &WearLaw{t: t, rt: rt, stats: stats} })
	t.Logf("wear law: %v", stats)
}

// The rare outcomes, reached by a script so every run reaches them (the random search may not),
// with a tally. The script is checked against the same model after each step.
func TestWearLawRareCases(t *testing.T) {
	discardLog(t)
	rt := newWearLawRT(t)
	l := &WearLaw{t: t, rt: rt, stats: map[string]int{}}
	if err := l.Given(); err != nil {
		t.Fatal(err)
	}
	idx := func(name string) int {
		for i, c := range wearCast {
			if c.name == name {
				return i
			}
		}
		t.Fatalf("no item %s", name)
		return 0
	}
	const (
		serpentine = 3
		humanoid   = 1
	)
	l.doAttempt("wear", idx("suit"), -1)
	l.doAttempt("wear", idx("cloak"), -1)
	l.doAttempt("unwear", idx("suit"), -1) // the cloak is over it
	l.doMove(idx("suit"), 1)               // a worn item is not let go
	l.doAttempt("wear", idx("boots"), -1)
	l.doAttempt("wear", idx("hooves"), -1) // *all: the feet are covered
	l.doAttempt("wear", idx("gloves"), -1) // an optional part the body cannot hold
	l.doAttempt("wear", idx("barding"), -1)
	l.doHook(hCanWear, 2)
	l.doAttempt("wear", idx("helm"), -1) // refused by the hook
	l.doHook(hCanWear, 5)                // a hook that edits its slot list
	l.doAttempt("wear", idx("helm"), -1)
	l.doHook(hOnWear, 3)
	l.doAttempt("wear", idx("cap"), -1)
	l.doHook(hCanWear, 0)
	l.doHook(hOnWear, 0)
	l.doForge(idx("helm2"), 0, 0) // an unknown id
	l.doForge(idx("undercap"), 8, idx("helm"))
	l.doRefresh()
	l.doSpecies(serpentine) // boots and gloves lose their slots; the suit and cloak stay; plate keeps torso1
	l.doAttempt("wear", idx("plate"), -1)
	l.doSpecies(0) // no body at all
	l.doSpecies(humanoid)
	l.doAttempt("wear", idx("vest"), hCanWear) // a hook that never returns, then the same without
	l.doAttempt("wear", idx("vest"), -1)
	l.doAttempt("unwear", idx("vest"), hCanRemove)
	l.doAttempt("unwear", idx("vest"), hOnRemove)
	l.doKill()
	l.doMove(idx("suit"), 2)
	l.doMove(idx("cloak"), 1)
	if l.bad != "" {
		t.Fatal(l.bad)
	}
	for _, k := range []string{"wear:ok", "wear:no room", "wear:refused by hook", "unwear:refused", "move:worn item kept", "refresh:cleared", "slow:cut off", "kill"} {
		if l.stats[k] == 0 {
			t.Errorf("the script never reached %q (%v)", k, l.stats)
		}
	}
}
