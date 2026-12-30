package luart

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"
)

// WornPersistLaw: the real world service, player and wearing code (lode/daemons/world.lua,
// lode/std/player.lua, lode/std/wearer.lua) in the real world harness (in-memory store, fake clock,
// restart of the runtime on the same store), for one player with a species who carries nine
// persistent items and a hat that is not persistent. Random actions: give an item, wear, remove,
// drop it on the floor (the floor is saved), pick it up, change species (also to one that does not
// resolve), put a stale claim on a floor item, and leave and come back, with or without a runtime
// restart, and between sessions: a species file that comes, goes or breaks, a stored species that is
// another (known, unknown, a number, none), a stored `w` that is junk (a string, empty, 513 ids, a
// bad id, a wrong slot, another item's slots), a stored node of a program that does not persist, and
// a stored floor node that carries `w`. The model reads the stored record and the species files and
// says what a login must give (doc/contracts/object-model.md, L18): an item worn on exactly its
// saved slots when the body is the same and they still fit, otherwise in the pack unworn; a node that
// cannot be rebuilt kept in `lost`; and what the next save must write. Checked after every step: the
// pack, the floor, the species name and the lost list equal the model; no item is lost or doubled;
// the stored record equals the model after each logout (w only on a worn item, species name kept);
// a record whose species cannot resolve is byte for byte unchanged after the session; a floor
// document never gets a `w` from a save.
type WornPersistLaw struct {
	t     *testing.T
	stats map[string]int
	bad   string

	w   *world
	m   *wmodel
	loc []int // per item: 0 gone, 1 pack, 2 floor
	// floor order, the species in the session and the disk state of the species file `flip`
	floor      []int
	species    string // the name the player holds, "" for none
	flip       int    // 0 the file is fine, 1 it is gone, 2 it is broken
	flipLoaded int    // what the running runtime saw
	protected  bool   // the stored species did not resolve: this session must not save
	before     string // the record as the session began, for a protected session
	lost       []any  // nodes that could not be rebuilt, as the record keeps them
	taint      bool   // the stored floor document carries a w that no save has replaced
	needStart  bool   // the next login needs a fresh runtime
	first      bool
	hatN       int
	logins     int
}

var wornCast = []struct {
	name   string
	covers []string
}{
	{"helm", []string{"head"}}, {"helm2", []string{"head"}}, {"cap", []string{"head@outer"}}, {"suit", []string{"torso"}},
	{"boots", []string{"foot*2"}}, {"gloves", []string{"hand*2", "finger@under*all?"}}, {"plate", []string{"torso@outer", "arm?"}},
	{"wings", []string{"wing*all"}}, {"mitts", []string{"hand@outer*all"}},
	{"hat", []string{"head@under"}}, // not persistent: the last item
}

const wornHat = 9

var wornBodies = map[string][]slot{
	"humanoid":   mkBody(shippedBodies["humanoid"]...),
	"quadruped":  mkBody(shippedBodies["quadruped"]...),
	"serpentine": mkBody(shippedBodies["serpentine"]...),
	"torso_only": mkBody(kc{"torso", 1}),
	"mixed":      mkBody(kc{"head", 1}, kc{"torso", 1}, kc{"arm", 2}, kc{"hand", 2}, kc{"leg", 2}, kc{"foot", 2}, kc{"wing", 2}),
	"flip":       mkBody(kc{"head", 1}, kc{"torso", 1}, kc{"arm", 2}, kc{"hand", 2}),
}

const wornFlipFile = `return { base = "humanoid", remove = { "leg*2", "foot*2" } }`

func wornLawFiles() map[string]string {
	files := map[string]string{
		"lode/defaults/world.lua":     `return { start = "areas/t/hall" }`,
		"areas/t/hall.lua":            `return room { name = "Hall", desc = "A bare hall." }`,
		"game/species/torso_only.lua": `return { body = { "torso" } }`,
		"game/species/mixed.lua":      `return { base = "humanoid", add = { "wing*2" } }`,
		"game/species/flip.lua":       wornFlipFile,
	}
	for i, c := range wornCast {
		q := make([]string, len(c.covers))
		for j, s := range c.covers {
			q[j] = strconv.Quote(s)
		}
		persist := "persist = true, "
		if i == wornHat {
			persist = ""
		}
		files["areas/t/pi_"+c.name+".lua"] = `return item { name = "` + c.name + `", desc = "x", ` + persist + `covers = { ` + strings.Join(q, ", ") + ` } }`
	}
	files["areas/t/lp.lua"] = `local P = {}
local function hall() return get_object("areas/t/hall") end
local function who() for _, o in ipairs(all_inventory(hall())) do if o.is_player then return o end end end
local function find(box, name) for _, o in ipairs(all_inventory(box)) do if o.name == name then return o end end end
local function ok(b) return b and "1" or "0" end
local function rawof(o)
  local x = o.worn
  return x == nil and "-" or type(x) == "table" and ("L:" .. table.concat(x, ",")) or "T:x"
end
function P:give(n) local o = clone_object("areas/t/pi_" .. n) local good = o:move(who()) if not good then destruct(o) end return ok(good) end
function P:wear(n) local p = who() return ok((p:wear(find(p, n)))) end
function P:unwear(n) local p = who() return ok((p:unwear(find(p, n)))) end
function P:drop(n) return ok((who():drop(n))) end
function P:take(n) return ok((who():take(n))) end
function P:species(s) who():set_species(s ~= "" and s or nil) end
function P:plant(n) local o = find(hall(), n) o.worn = { "head1" } find_object("lode/daemons/world"):mark_dirty(hall()) end
function P:dump()
  local p = who()
  local pack, floor = {}, {}
  for _, o in ipairs(all_inventory(p)) do pack[#pack + 1] = o.name .. "=" .. rawof(o) end
  for _, o in ipairs(all_inventory(hall())) do if not o.is_living then floor[#floor + 1] = o.name .. "=" .. rawof(o) end end
  return tostring(p:species_name() or "-") .. "|" .. table.concat(pack, ";") .. "|" .. table.concat(floor, ";") .. "|" .. #(p.lost or {})
end
return P`
	return files
}

func (l *WornPersistLaw) Runs() int       { return 20 }
func (l *WornPersistLaw) MaxActions() int { return 24 }

func (l *WornPersistLaw) fail(msg string) {
	if l.bad == "" {
		l.bad = msg
	}
}

func (l *WornPersistLaw) tally(k string) { l.stats[k]++ }

func (l *WornPersistLaw) Given() error {
	l.bad, l.species, l.flip, l.flipLoaded, l.protected, l.before = "", "", 0, 0, false, ""
	l.lost, l.taint, l.needStart, l.first, l.hatN, l.floor, l.logins = nil, false, false, true, 0, nil, 0
	l.m = &wmodel{}
	for _, c := range wornCast {
		l.m.items = append(l.m.items, &witem{name: c.name, parts: mustParse(c.covers...)})
	}
	l.loc = make([]int, len(wornCast))
	l.w = newWorld(l.t, "", wornLawFiles())
	l.login()
	l.doSpecies(0) // humanoid
	for i := range wornHat {
		l.doGive(i)
	}
	return l.errOf()
}

func (l *WornPersistLaw) errOf() error {
	if l.bad != "" {
		return fmt.Errorf("setup: %s", l.bad)
	}
	return nil
}

func (l *WornPersistLaw) lp(fn string, args ...string) string {
	var ret string
	err := l.w.rt.guard(func() error {
		class, err := l.w.rt.load("areas/t/lp")
		if err != nil {
			return err
		}
		self := l.w.rt.L.NewTable()
		l.w.rt.L.SetMetatable(self, class)
		params := []lua.LValue{self}
		for _, a := range args {
			params = append(params, lua.LString(a))
		}
		if err := l.w.rt.L.CallByParam(lua.P{Fn: l.w.rt.L.GetField(class, fn), NRet: 1, Protect: true}, params...); err != nil {
			return err
		}
		ret = l.w.rt.L.Get(-1).String()
		l.w.rt.L.Pop(1)
		return nil
	})
	if err != nil {
		l.fail(fmt.Sprintf("%s(%v) raised: %v", fn, args, err))
	}
	return ret
}

// ---- the model of a login, from the stored record ----

// asList is v when it is a JSON list (an empty Lua table is saved as {}, so that is not one).
func asList(v any) []any {
	list, _ := v.([]any)
	return list
}

var wornSlotID = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// slotList: the ids of a stored or live worn list when it is a list of 1 to 512 slot ids.
func slotList(v any) (raw, bool) {
	list, ok := v.([]any)
	if !ok || len(list) == 0 || len(list) > 512 {
		return raw{}, false
	}
	ids := make([]string, len(list))
	for i, e := range list {
		s, ok := e.(string)
		if !ok || !wornSlotID.MatchString(s) {
			return raw{}, false
		}
		ids[i] = s
	}
	return rawList(ids...), true
}

func (l *WornPersistLaw) resolvable(name string) bool {
	if _, ok := wornBodies[name]; !ok {
		return false
	}
	return name != "flip" || l.flipLoaded == 0
}

func (l *WornPersistLaw) itemOf(path string) int {
	for i, c := range wornCast {
		if path == "areas/t/pi_"+c.name {
			return i
		}
	}
	return -1
}

func (l *WornPersistLaw) setSpecies(name string) {
	if name != "" && l.resolvable(name) {
		l.species, l.m.body = name, wornBodies[name]
	} else {
		l.species, l.m.body = "", nil
	}
}

func (l *WornPersistLaw) refresh() {
	l.m.cleared = nil
	l.m.scan(true)
	if len(l.m.cleared) > 0 {
		l.tally("login or species change cleared a claim")
	}
	l.m.cleared = nil
}

// login brings the player in. The model reads the stored record, as doc/contracts/object-model.md
// L18 says, and the lib's dump must agree.
func (l *WornPersistLaw) login() {
	fresh := l.needStart || l.first
	if !fresh && l.logins%3 == 0 {
		fresh = true // now and then, a new runtime even when nothing forces it
	}
	l.logins++
	if fresh && !l.first {
		l.w = restart(l.t, l.w)
	}
	if fresh {
		l.flipLoaded, l.needStart = l.flip, false
	}
	l.w.join(1, "alice", "alice", l.first)
	l.first = false
	doc := l.w.docs["player/alice"]
	l.before = doc
	l.m.pack = nil
	if fresh { // the floor is rebuilt from its document: a stale claim on a floor item is gone
		for _, i := range l.floor {
			l.m.items[i].raw = raw{}
		}
	}
	for i := range l.loc {
		if l.loc[i] == 1 {
			l.loc[i] = 0
		}
	}
	var rec map[string]any
	_ = json.Unmarshal([]byte(doc), &rec)
	l.protected = false
	if s, ok := rec["species"].(string); ok && !l.resolvable(s) {
		l.protected = true
		l.setSpecies("")
		l.tally("login with a species that does not resolve")
	} else if ok {
		l.setSpecies(s)
	} else {
		l.setSpecies("")
	}
	nodes := append(asList(rec["inv"]), asList(rec["lost"])...)
	l.lost = nil
	for _, n := range nodes {
		node, _ := n.(map[string]any)
		p, _ := node["p"].(string)
		i := l.itemOf(p)
		if i < 0 || i == wornHat || l.loc[i] != 0 {
			l.lost = append(l.lost, n)
			continue
		}
		l.loc[i] = 1
		l.m.items[i].raw = raw{}
		if r, ok := slotList(node["w"]); ok {
			l.m.items[i].raw = r
		}
		l.m.pack = append(l.m.pack, i)
	}
	l.refresh()
	l.verify("login")
}

// logout leaves the world and checks the record the save wrote.
func (l *WornPersistLaw) logout() {
	l.w.advance(11 * time.Second)
	l.checkFloor("before logout")
	l.w.line(1, "/quit")
	l.w.pump()
	doc := l.w.docs["player/alice"]
	if l.protected {
		if doc != l.before {
			l.fail(fmt.Sprintf("a record whose species does not resolve was rewritten:\n was %s\n now %s", l.before, doc))
		}
		l.tally("protected record kept")
		return
	}
	// an empty Lua table is saved as {}: only a list counts as one
	var rawRec map[string]any
	if err := json.Unmarshal([]byte(doc), &rawRec); err != nil {
		l.fail(fmt.Sprintf("the record is not JSON: %q", doc))
		return
	}
	rec := struct {
		Species any
		Inv     []map[string]any
		Lost    []any
	}{Species: rawRec["species"]}
	for _, n := range asList(rawRec["inv"]) {
		node, _ := n.(map[string]any)
		rec.Inv = append(rec.Inv, node)
	}
	rec.Lost = asList(rawRec["lost"])
	var wantSpecies any
	if l.species != "" {
		wantSpecies = l.species
	}
	if !reflect.DeepEqual(rec.Species, wantSpecies) {
		l.fail(fmt.Sprintf("the record keeps species %v, want %v", rec.Species, wantSpecies))
		return
	}
	var want []string
	for _, i := range l.m.pack {
		if i != wornHat {
			want = append(want, wornCast[i].name+"="+l.m.items[i].raw.String())
		}
	}
	var got []string
	seen := map[string]bool{}
	for _, n := range rec.Inv {
		p, _ := n["p"].(string)
		i := l.itemOf(p)
		u, _ := n["u"].(string)
		if i < 0 || u == "" || seen[u] {
			l.fail(fmt.Sprintf("a node has no program or a doubled id: %v", n))
			return
		}
		seen[u] = true
		r := raw{}
		if w, ok := n["w"]; ok {
			var good bool
			if r, good = slotList(w); !good {
				l.fail(fmt.Sprintf("the record has a bad w: %v", n))
				return
			}
			l.tally("record with w")
		}
		got = append(got, wornCast[i].name+"="+r.String())
	}
	if strings.Join(got, ";") != strings.Join(want, ";") {
		l.fail(fmt.Sprintf("the record holds %v, the model %v", got, want))
		return
	}
	if !reflect.DeepEqual(rec.Lost, l.lost) && (len(rec.Lost) != 0 || len(l.lost) != 0) {
		l.fail(fmt.Sprintf("the lost list is %v, want %v", rec.Lost, l.lost))
	}
}

// ---- the session ----

func (l *WornPersistLaw) dumpWant() string {
	name := "-"
	if l.species != "" {
		name = l.species
	}
	var pack, floor []string
	for _, i := range l.m.pack {
		pack = append(pack, wornCast[i].name+"="+l.m.items[i].raw.String())
	}
	for _, i := range l.floor {
		floor = append(floor, wornCast[i].name+"="+l.m.items[i].raw.String())
	}
	return fmt.Sprintf("%s|%s|%s|%d", name, strings.Join(pack, ";"), strings.Join(floor, ";"), len(l.lost))
}

func (l *WornPersistLaw) verify(step string) {
	if l.bad != "" {
		return
	}
	if got, want := l.lp("dump"), l.dumpWant(); got != want {
		l.fail(fmt.Sprintf("after %s:\n got  %s\n want %s", step, got, want))
	}
}

// checkFloor compares the saved floor with the model, and looks for a w.
func (l *WornPersistLaw) checkFloor(step string) {
	doc := l.w.floor()
	var rec map[string]any
	if doc != "" {
		if err := json.Unmarshal([]byte(doc), &rec); err != nil {
			l.fail(fmt.Sprintf("%s: the floor document is not JSON: %q", step, doc))
			return
		}
	}
	var got, want []string
	for _, n := range asList(rec["items"]) {
		node, _ := n.(map[string]any)
		p, _ := node["p"].(string)
		got = append(got, strconv.Itoa(l.itemOf(p)))
	}
	for _, i := range l.floor {
		want = append(want, strconv.Itoa(i))
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		l.fail(fmt.Sprintf("%s: the saved floor holds items %v, the model %v (%s)", step, got, want, doc))
		return
	}
	if !l.taint && strings.Contains(doc, `"w"`) {
		l.fail(fmt.Sprintf("%s: a floor document holds a w: %s", step, doc))
	}
}

func (l *WornPersistLaw) flush(step string) {
	l.w.advance(11 * time.Second)
	l.taint = false // the floor was changed, so a save wrote it again
	l.checkFloor(step)
}

func (l *WornPersistLaw) idx(i int) int { return i % len(wornCast) }

func (l *WornPersistLaw) doGive(i int) {
	i = l.idx(i)
	if l.bad != "" || l.protected || l.loc[i] != 0 {
		return
	}
	if got := l.lp("give", wornCast[i].name); got != "1" {
		l.fail("give " + wornCast[i].name + " was refused")
		return
	}
	l.loc[i] = 1
	l.m.items[i].raw = raw{}
	l.m.pack = append(l.m.pack, i)
	l.verify("give " + wornCast[i].name)
}

func (l *WornPersistLaw) doWear(i int, off bool) {
	i = l.idx(i)
	if l.bad != "" || l.loc[i] != 1 {
		return
	}
	l.m.scan(false)
	it := l.m.items[i]
	want, fn := false, "wear"
	if off {
		fn = "unwear"
		if it.raw.kind != 0 && l.m.removable(i) {
			it.raw, want = raw{}, true
		}
	} else if it.raw.kind == 0 {
		if ids, ok := l.m.plan(i); ok {
			it.raw, want = rawList(ids...), true
			l.tally("worn in a session")
		}
	}
	if got := l.lp(fn, wornCast[i].name); got != map[bool]string{true: "1", false: "0"}[want] {
		l.fail(fmt.Sprintf("%s %s: lib says %q, model %v", fn, wornCast[i].name, got, want))
		return
	}
	l.verify(fn + " " + wornCast[i].name)
}

func (l *WornPersistLaw) doDrop(i int) {
	i = l.idx(i)
	if l.bad != "" || l.protected || l.loc[i] != 1 || i == wornHat {
		return
	}
	l.m.scan(false)
	want := l.m.items[i].raw.kind == 0
	if got := l.lp("drop", wornCast[i].name); (got == "1") != want {
		l.fail(fmt.Sprintf("drop %s: lib says %q, model %v", wornCast[i].name, got, want))
		return
	}
	if want {
		l.m.dropFromPack(i)
		l.loc[i] = 2
		l.floor = append(l.floor, i)
		l.m.items[i].raw = raw{}
		l.tally("dropped")
		l.flush("drop " + wornCast[i].name)
	} else {
		l.tally("a worn item cannot be dropped")
	}
	l.verify("drop " + wornCast[i].name)
}

func (l *WornPersistLaw) removeFloor(i int) {
	for j, f := range l.floor {
		if f == i {
			l.floor = append(l.floor[:j:j], l.floor[j+1:]...)
			return
		}
	}
}

func (l *WornPersistLaw) doTake(i int) {
	i = l.idx(i)
	if l.bad != "" || l.protected || l.loc[i] != 2 {
		return
	}
	if got := l.lp("take", wornCast[i].name); got != "1" {
		l.fail("take " + wornCast[i].name + " was refused")
		return
	}
	l.removeFloor(i)
	l.loc[i] = 1
	l.m.items[i].raw = raw{} // a stale claim left on the floor item goes with the move
	l.m.pack = append(l.m.pack, i)
	l.flush("take " + wornCast[i].name)
	l.verify("take " + wornCast[i].name)
}

func (l *WornPersistLaw) doPlant(i int) {
	i = l.idx(i)
	if l.bad != "" || l.loc[i] != 2 {
		return
	}
	l.lp("plant", wornCast[i].name)
	l.m.items[i].raw = rawList("head1")
	l.tally("a stale claim on a floor item")
	l.flush("plant " + wornCast[i].name)
	l.verify("plant")
}

func (l *WornPersistLaw) doSpecies(k int) {
	if l.bad != "" {
		return
	}
	names := []string{"humanoid", "quadruped", "serpentine", "torso_only", "mixed", "flip", "ghost", ""}
	name := names[k%len(names)]
	l.lp("species", name)
	l.setSpecies(name)
	l.refresh()
	l.verify("species " + name)
}

// cycle leaves, changes what is stored, and comes back.
func (l *WornPersistLaw) cycle(kind, a, b int) {
	if l.bad != "" {
		return
	}
	l.logout()
	if l.bad != "" {
		return
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(l.w.docs["player/alice"]), &rec); err != nil {
		l.fail("the record is not JSON: " + l.w.docs["player/alice"])
		return
	}
	inv := asList(rec["inv"])
	save := func() {
		out, _ := json.Marshal(rec)
		l.w.docs["player/alice"] = string(out)
	}
	switch kind % 7 {
	case 1: // a species file comes, goes or breaks
		l.flip = (l.flip + 1 + a%2) % 3
		src := map[int]string{0: wornFlipFile, 2: "return {"}[l.flip]
		if l.flip == 1 {
			_ = os.Remove(l.w.dir + "/game/species/flip.lua")
		} else {
			write(l.t, l.w.dir, "game/species/flip.lua", src)
		}
		l.needStart = true
		l.tally("species file changed")
	case 2: // the stored species is another
		names := []any{"humanoid", "quadruped", "serpentine", "torso_only", "mixed", "flip", "ghost", "", 5.0, nil}
		if v := names[a%len(names)]; v == nil {
			delete(rec, "species")
		} else {
			rec["species"] = v
		}
		save()
		l.tally("stored species edited")
	case 3, 6: // a bad w, or another item's slots
		if len(inv) == 0 {
			break
		}
		node, _ := inv[a%len(inv)].(map[string]any)
		long := make([]any, 513)
		for i := range long {
			long[i] = "head1"
		}
		junk := []any{"head1", []any{}, long, []any{"Head 1"}, []any{1.0}, []any{"torso1"}, []any{"head1", "head1"}, []any{"foot1", "foot2"}}
		if kind%7 == 6 {
			other, _ := inv[b%len(inv)].(map[string]any)
			node["w"] = other["w"]
			l.tally("a node with another node's slots")
		} else {
			node["w"] = junk[b%len(junk)]
			l.tally("a node with a bad w")
		}
		save()
	case 4: // a node of a program that does not persist
		l.hatN++
		rec["inv"] = append(inv, map[string]any{"p": "areas/t/pi_hat", "u": "hat" + strconv.Itoa(l.hatN), "w": []any{"head1"}})
		save()
		l.tally("a node that cannot be rebuilt")
	case 5: // a floor node that carries w
		if len(l.floor) == 0 {
			break
		}
		var floor map[string]any
		if err := json.Unmarshal([]byte(l.w.docs["world/room/"+hall]), &floor); err != nil {
			break
		}
		items := asList(floor["items"])
		if len(items) == 0 {
			break
		}
		items[0].(map[string]any)["w"] = []any{"head1"}
		out, _ := json.Marshal(floor)
		l.w.docs["world/room/"+hall] = string(out)
		l.taint, l.needStart = true, true
		l.tally("a floor node with w")
	}
	l.login()
}

func (l *WornPersistLaw) Actions() []lexlegis.ActionDef {
	item := gen.Int(0, len(wornCast)-1)
	return []lexlegis.ActionDef{
		lexlegis.Action("give", lexlegis.Inputs{lexlegis.In("item", item)}, l.doGive),
		lexlegis.Action("wear", lexlegis.Inputs{lexlegis.In("item", item)}, func(i int) { l.doWear(i, false) }),
		lexlegis.Action("remove", lexlegis.Inputs{lexlegis.In("item", item)}, func(i int) { l.doWear(i, true) }),
		lexlegis.Action("drop", lexlegis.Inputs{lexlegis.In("item", item)}, l.doDrop),
		lexlegis.Action("take", lexlegis.Inputs{lexlegis.In("item", item)}, l.doTake),
		lexlegis.Action("plant", lexlegis.Inputs{lexlegis.In("item", item)}, l.doPlant),
		lexlegis.Action("species", lexlegis.Inputs{lexlegis.In("name", gen.Int(0, 7))}, l.doSpecies),
		lexlegis.Action("relog", lexlegis.Inputs{
			lexlegis.In("damage", gen.Int(0, 13)), lexlegis.In("a", gen.Int(0, 9)), lexlegis.In("b", gen.Int(0, 9)),
		}, l.cycle),
	}
}

func (l *WornPersistLaw) Check(c *lexlegis.C) { c.Verify(l.bad == "", "%s", l.bad) }

func TestWornPersistLaw(t *testing.T) {
	discardLog(t)
	stats := map[string]int{}
	lexlegis.Run(t, func() *WornPersistLaw { return &WornPersistLaw{t: t, stats: stats} })
	t.Logf("worn persist law: %v", stats)
}

// The rare outcomes, by script (the random search may not reach each one): worn gear that survives a
// relog, a species that changes or fails, bad and foreign slot lists, a node that cannot be rebuilt,
// a stale claim on the floor and a floor node with w. The same model checks every step.
func TestWornPersistRareCases(t *testing.T) {
	discardLog(t)
	l := &WornPersistLaw{t: t, stats: map[string]int{}}
	if err := l.Given(); err != nil {
		t.Fatal(err)
	}
	const helm, helm2, cap_, suit, boots, gloves, plate, wings, mitts, hat = 0, 1, 2, 3, 4, 5, 6, 7, 8, 9
	for _, i := range []int{helm, boots, plate, gloves, suit} {
		l.doWear(i, false)
	}
	l.doGive(hat)
	l.doWear(hat, false)
	l.doDrop(helm) // worn: refused
	l.doDrop(cap_)
	l.doPlant(cap_)
	l.cycle(0, 0, 0) // leave and come back as the record says
	l.doSpecies(2)   // serpentine: the plate keeps its torso, boots and gloves go
	l.cycle(0, 0, 0)
	l.doSpecies(0) // humanoid
	l.doWear(boots, false)
	l.doWear(mitts, false)
	l.doTake(cap_)
	l.cycle(2, 1, 0) // the stored species becomes quadruped
	l.cycle(3, 0, 1) // an empty w
	l.cycle(3, 1, 2) // 513 ids
	l.cycle(6, 0, 1) // another node's slots
	l.cycle(4, 0, 0) // a node that is not persistent
	l.doWear(wings, false)
	l.doWear(helm2, false)
	l.cycle(1, 0, 0) // the file flip is gone
	l.cycle(2, 5, 0) // the stored species is flip, which does not resolve: nothing is saved
	l.doWear(helm, false)
	l.cycle(2, 0, 0) // humanoid again
	l.doDrop(cap_)
	l.cycle(5, 0, 0) // a floor node with w
	l.doTake(cap_)
	l.cycle(1, 1, 0) // flip is broken
	l.cycle(2, 6, 0) // ghost
	l.cycle(2, 0, 0)
	if l.bad != "" {
		t.Fatal(l.bad)
	}
	for _, k := range []string{"worn in a session", "dropped", "a worn item cannot be dropped", "record with w", "stored species edited",
		"login or species change cleared a claim", "login with a species that does not resolve", "protected record kept", "a node with a bad w",
		"a node that cannot be rebuilt", "species file changed", "a stale claim on a floor item", "a floor node with w", "a node with another node's slots"} {
		if l.stats[k] == 0 {
			t.Errorf("the script never reached %q (%v)", k, l.stats)
		}
	}
}
