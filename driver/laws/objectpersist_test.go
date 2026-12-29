package laws_test

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// The driver keeps no object graph. The contract's rules for the lib are: a container is saved as
// one document built from its live contents; a room is not saved before its restore finished; a
// failed restore never overwrites the stored data; an item whose uid is already live is skipped.
// This test lib follows those rules with the efuns the contract lists.
const omPersistMaster = `local M = {}
local ROOMS = {a = true, b = true}
function M:create() self.live = {}; self.ready = {}; self.rm = {} end
function M:connect() end
function M:disconnect() end
function M:heartbeat() end
local function room(self, n)
  if not self.rm[n] then self.rm[n] = get_object("rooms/" .. n) end
  return self.rm[n]
end
local function node(o)
  local n = {p = object_path(o), u = o.u, s = {n = o.n}}
  local kids = all_inventory(o)
  if #kids > 0 then n.c = {}; for i, k in ipairs(kids) do n.c[i] = node(k) end end
  return n
end
local function dump(o)
  local t = {}
  for _, k in ipairs(all_inventory(o)) do
    local inner = #all_inventory(k) > 0 and ("[" .. dump(k) .. "]") or ""
    t[#t + 1] = k.u .. ":" .. k.n .. inner
  end
  return table.concat(t, ",")
end
local function build(self, n, dest)
  if self.live[n.u] then return end
  local o = clone_object(n.p)
  o.u, o.n = n.u, n.s.n
  self.live[o.u] = o
  move_object(o, dest)
  for _, c in ipairs(n.c or {}) do build(self, c, o) end
end
function M:restored(key, data, err)
  local name = key:match("([^/]+)$")
  if err then send(1, "loadfail " .. name .. ";"); return end
  for _, n in ipairs(data and data.nodes or {}) do build(self, n, room(self, name)) end
  self.ready[name] = true
  send(1, "loaded " .. name .. ";")
end
function M:input(id, line)
  local op, a, b, c = line:match("^(%S+)%s*(%S*)%s*(%S*)%s*(%S*)$")
  local r
  if op == "spawn" then -- room kind uid
    if not self.ready[a] then r = "noready" else
      local o = clone_object("kinds/" .. b)
      o.u, o.n = c, 0
      self.live[c] = o
      move_object(o, room(self, a))
      r = "ok"
    end
  elseif op == "move" then -- uid dest(room or uid)
    if ROOMS[b] and not self.ready[b] then r = "noready"
    else r = tostring((move_object(self.live[a], ROOMS[b] and room(self, b) or self.live[b]))) end
  elseif op == "bump" then
    self.live[a].n = self.live[a].n + 1; r = "ok"
  elseif op == "destroy" then
    destruct(self.live[a]); self.live[a] = nil; r = "ok"
  elseif op == "save" then
    if not self.ready[a] then r = "noready" else
      local t = {}
      for i, k in ipairs(all_inventory(room(self, a))) do t[i] = node(k) end
      save_object("world/room/" .. a, {v = 1, nodes = t, d = dump(room(self, a))}); r = "ok"
    end
  elseif op == "load" then
    if self.ready[a] then r = "loaded" else restore_object("world/room/" .. a, self, "restored"); r = "asked" end
  elseif op == "badsave" then
    r = tostring(not pcall(save_object, "world/room/zz", {held = room(self, "a")}))
  elseif op == "dump" then
    r = self.ready[a] and dump(room(self, a)) or "unloaded"
  end
  send(1, r .. "\n")
end
return M`

var omPersistFiles = map[string]string{
	"master.lua":     omPersistMaster,
	"rooms/a.lua":    `return {}`,
	"rooms/b.lua":    `return {}`,
	"kinds/item.lua": `return {}`,
	"kinds/bag.lua":  `return {}`,
}

// pmNode is one saved or live item: uid, state and contents.
type pmNode struct {
	U string
	N int
	C []*pmNode
}

func (n *pmNode) String() string {
	s := fmt.Sprintf("%s:%d", n.U, n.N)
	if len(n.C) > 0 {
		s += "[" + pmJoin(n.C) + "]"
	}
	return s
}

func pmJoin(ns []*pmNode) string {
	p := make([]string, len(ns))
	for i, n := range ns {
		p[i] = n.String()
	}
	return strings.Join(p, ",")
}

// ObjectPersistLaw: save a room, restart the runtime on the same store, load it: the contents
// equal what was saved, in order. Between saves, the live state is what the model says. A room
// is not saved or changed before its restore finished, a damaged document is never overwritten
// by a room that did not load, an item whose uid is already live is not made twice, and
// save_object refuses a value that holds an object.
type ObjectPersistLaw struct {
	dir   string
	rt    *luart.Runtime
	h     *omHost
	bad   string
	seq   int
	ready map[string]bool
	live  map[string]*pmNode   // by uid
	box   map[string][]*pmNode // container ("a", "b" or a uid) -> contents
	where map[string]string    // uid -> container
	snap  map[string][]*pmNode // what the store should hold, per room
	junk  map[string]bool      // rooms whose stored document is damaged
	bags  map[string]bool
}

func (*ObjectPersistLaw) Runs() int       { return 25 }
func (*ObjectPersistLaw) MaxActions() int { return 30 }

func (l *ObjectPersistLaw) boot() error {
	if l.rt != nil {
		l.rt.Close()
	}
	l.h.loads, l.h.timers = nil, map[int64]func() error{}
	var err error
	l.rt, err = luart.New(luart.Config{LibDir: l.dir}, l.h)
	l.ready = map[string]bool{}
	l.live = map[string]*pmNode{}
	l.box = map[string][]*pmNode{"a": nil, "b": nil}
	l.where = map[string]string{}
	l.bags = map[string]bool{}
	return err
}

func (l *ObjectPersistLaw) Given() error {
	var err error
	if l.dir, err = os.MkdirTemp("", "objpersist"); err != nil {
		return err
	}
	if err = omWrite(l.dir, omPersistFiles); err != nil {
		return err
	}
	l.h = newOMHost()
	l.bad, l.seq = "", 0
	l.snap, l.junk = map[string][]*pmNode{}, map[string]bool{}
	return l.boot()
}

func (l *ObjectPersistLaw) AfterRun() error {
	if l.rt != nil {
		l.rt.Close()
	}
	return os.RemoveAll(l.dir)
}

func (l *ObjectPersistLaw) failf(format string, args ...any) {
	if l.bad == "" {
		l.bad = fmt.Sprintf(format, args...)
	}
}

// ask runs one command, then the loads it started, and returns everything the lib sent.
func (l *ObjectPersistLaw) ask(cmd string) string {
	l.h.sent[1] = ""
	if err := l.rt.Input(1, cmd); err != nil {
		l.failf("%q: %v", cmd, err)
	}
	for len(l.h.loads) > 0 {
		loads := l.h.loads
		l.h.loads = nil
		for _, f := range loads {
			if err := f(); err != nil {
				l.failf("%q: %v", cmd, err)
			}
		}
	}
	s := l.h.sent[1]
	l.h.sent[1] = ""
	return s
}

func (l *ObjectPersistLaw) expect(cmd, want string) {
	if got := l.ask(cmd); strings.TrimSuffix(got, "\n") != want {
		l.failf("%q: the lib said %q, want %q", cmd, got, want)
	}
}

func (l *ObjectPersistLaw) add(c string, n *pmNode) {
	l.box[c] = append(l.box[c], n)
	l.where[n.U] = c
}

func (l *ObjectPersistLaw) remove(n *pmNode) {
	c := l.where[n.U]
	l.box[c] = slices.DeleteFunc(slices.Clone(l.box[c]), func(x *pmNode) bool { return x == n })
	delete(l.where, n.U)
}

// tree rebuilds the contents of container c as nodes (the model keeps flat lists).
func (l *ObjectPersistLaw) tree(c string) []*pmNode {
	var out []*pmNode
	for _, n := range l.box[c] {
		t := &pmNode{U: n.U, N: n.N, C: l.tree(n.U)}
		out = append(out, t)
	}
	return out
}

func (l *ObjectPersistLaw) inside(c, uid string) bool { // is container c uid, or inside uid?
	for ; c != ""; c = l.where[c] {
		if c == uid {
			return true
		}
	}
	return false
}

func (l *ObjectPersistLaw) uids() []string {
	u := make([]string, 0, len(l.live))
	for k := range l.live {
		u = append(u, k)
	}
	slices.Sort(u)
	return u
}

func pick[T any](i int, xs []T) (T, bool) {
	var zero T
	if len(xs) == 0 {
		return zero, false
	}
	return xs[i%len(xs)], true
}

func (l *ObjectPersistLaw) spawnStep(room string, bag bool) {
	l.seq++
	uid, kind := fmt.Sprintf("u%d", l.seq), "item"
	if bag {
		kind = "bag"
	}
	if !l.ready[room] {
		omTally.noready.Add(1)
		l.expect(fmt.Sprintf("spawn %s %s %s", room, kind, uid), "noready")
		return
	}
	n := &pmNode{U: uid}
	l.live[uid], l.bags[uid] = n, bag
	l.add(room, n)
	l.expect(fmt.Sprintf("spawn %s %s %s", room, kind, uid), "ok")
}

func (l *ObjectPersistLaw) moveStep(i, j int) {
	uid, ok := pick(i, l.uids())
	if !ok {
		return
	}
	dests := []string{"a", "b"}
	for _, u := range l.uids() {
		if l.bags[u] && !l.inside(u, uid) {
			dests = append(dests, u)
		}
	}
	dest, _ := pick(j, dests)
	n := l.live[uid]
	switch {
	case (dest == "a" || dest == "b") && !l.ready[dest]:
		omTally.noready.Add(1)
		l.expect(fmt.Sprintf("move %s %s", uid, dest), "noready")
	case l.where[uid] == dest:
		l.expect(fmt.Sprintf("move %s %s", uid, dest), "true")
	default:
		l.remove(n)
		l.add(dest, n)
		l.expect(fmt.Sprintf("move %s %s", uid, dest), "true")
	}
}

func (l *ObjectPersistLaw) bumpStep(i int) {
	if uid, ok := pick(i, l.uids()); ok {
		l.live[uid].N++
		l.expect("bump "+uid, "ok")
	}
}

func (l *ObjectPersistLaw) destroyStep(i int) {
	uid, ok := pick(i, l.uids())
	if !ok {
		return
	}
	n, home := l.live[uid], l.where[uid]
	l.remove(n)
	for _, k := range l.box[uid] { // the contents spill to where it was
		l.add(home, k)
	}
	delete(l.box, uid)
	delete(l.live, uid)
	l.expect("destroy "+uid, "ok")
}

func (l *ObjectPersistLaw) saveStep(room string) {
	if !l.ready[room] {
		omTally.noready.Add(1)
		l.expect("save "+room, "noready") // and the store must stay as it was (see Check)
		return
	}
	l.snap[room] = l.tree(room)
	delete(l.junk, room)
	l.expect("save "+room, "ok")
}

func (l *ObjectPersistLaw) loadStep(room string) {
	switch {
	case l.ready[room]:
		l.expect("load "+room, "loaded")
	case l.junk[room]:
		omTally.corrupt.Add(1)
		l.expect("load "+room, "asked\nloadfail "+room+";")
	default:
		for _, n := range l.snap[room] {
			l.rebuild(n, room)
		}
		l.ready[room] = true
		l.expect("load "+room, "asked\nloaded "+room+";")
	}
}

func (l *ObjectPersistLaw) rebuild(n *pmNode, dest string) {
	if _, dup := l.live[n.U]; dup {
		omTally.dup.Add(1)
		return
	}
	c := &pmNode{U: n.U, N: n.N}
	l.live[n.U] = c
	l.bags[n.U] = len(n.C) > 0 // a saved container stays one
	l.add(dest, c)
	for _, k := range n.C {
		l.rebuild(k, n.U)
	}
}

func (l *ObjectPersistLaw) restartStep() {
	if err := l.boot(); err != nil {
		l.failf("restart: %v", err)
	}
}

func (l *ObjectPersistLaw) corruptStep(room string) {
	l.h.docs["world/room/"+room] = "{ not json"
	l.snap[room] = nil
	l.junk[room] = true
}

func (l *ObjectPersistLaw) Actions() []lexlegis.ActionDef {
	room := lexlegis.In("room", gen.Choice([]string{"a", "b"}))
	i, j := lexlegis.In("i", gen.Int(0, 99)), lexlegis.In("j", gen.Int(0, 99))
	return []lexlegis.ActionDef{
		lexlegis.Action("load", lexlegis.Inputs{room}, l.loadStep),
		lexlegis.Action("spawn_item", lexlegis.Inputs{room}, func(r string) { l.spawnStep(r, false) }),
		lexlegis.Action("spawn_bag", lexlegis.Inputs{room}, func(r string) { l.spawnStep(r, true) }),
		lexlegis.Action("move", lexlegis.Inputs{i, j}, l.moveStep),
		lexlegis.Action("bump", lexlegis.Inputs{i}, l.bumpStep),
		lexlegis.Action("destroy", lexlegis.Inputs{i}, l.destroyStep),
		lexlegis.Action("save", lexlegis.Inputs{room}, l.saveStep),
		lexlegis.Action("restart", lexlegis.Inputs{}, l.restartStep),
		lexlegis.Action("corrupt", lexlegis.Inputs{room}, l.corruptStep),
		lexlegis.Action("save_object_of_an_object", lexlegis.Inputs{}, func() {
			before := len(l.h.docs)
			l.expect("badsave", "true")
			if _, ok := l.h.docs["world/room/zz"]; ok || len(l.h.docs) != before {
				l.failf("save_object wrote a value that holds an object")
			}
		}),
	}
}

// stored decodes a saved room document into nodes.
func pmStored(doc string) ([]*pmNode, error) {
	var d struct {
		Nodes json.RawMessage `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(doc), &d); err != nil {
		return nil, err
	}
	var conv func(raw json.RawMessage) []*pmNode
	conv = func(raw json.RawMessage) []*pmNode {
		var list []struct {
			U string `json:"u"`
			S struct {
				N int `json:"n"`
			} `json:"s"`
			C json.RawMessage `json:"c"`
		}
		if json.Unmarshal(raw, &list) != nil { // an empty Lua table may encode as {}
			return nil
		}
		var out []*pmNode
		for _, e := range list {
			out = append(out, &pmNode{U: e.U, N: e.S.N, C: conv(e.C)})
		}
		return out
	}
	return conv(d.Nodes), nil
}

func (l *ObjectPersistLaw) Check(c *lexlegis.C) {
	c.Verify(l.bad == "", "%s", l.bad)
	for _, room := range []string{"a", "b"} {
		want := "unloaded"
		if l.ready[room] {
			want = pmJoin(l.tree(room))
		}
		got := strings.TrimSuffix(l.ask("dump "+room), "\n")
		c.Verify(got == want, "room %s holds %q, model says %q", room, got, want)
		doc, there := l.h.docs["world/room/"+room]
		switch {
		case l.junk[room]:
			c.Verify(doc == "{ not json", "the damaged document of room %s was overwritten: %q", room, doc)
		case l.snap[room] == nil && !there:
		case !there:
			c.Verify(false, "room %s was saved but the store has no document", room)
		default:
			got, err := pmStored(doc)
			c.Verify(err == nil, "room %s: stored document %q: %v", room, doc, err)
			c.Verify(pmJoin(got) == pmJoin(l.snap[room]), "room %s stored %q, model says %q", room, pmJoin(got), pmJoin(l.snap[room]))
		}
	}
	c.Verify(len(l.h.docs) <= 2, "unexpected documents: %v", l.h.docs)
}

func TestObjectPersistLaw(t *testing.T) {
	lexlegis.Run(t, func() *ObjectPersistLaw { return &ObjectPersistLaw{} })
}

// The rare cases as fixed scripts: a copy of a moved item (a crash between two saves) is kept
// once, a damaged document survives a save from a room that never loaded, an unloaded room refuses.
func TestObjectPersistRareCases(t *testing.T) {
	l := &ObjectPersistLaw{}
	if err := l.Given(); err != nil {
		t.Fatal(err)
	}
	defer l.AfterRun()
	l.spawnStep("a", false) // refused: not loaded yet
	l.loadStep("a")
	l.loadStep("b")
	l.spawnStep("a", true)
	l.spawnStep("a", false)
	l.moveStep(1, 2) // item into a bag or a room: any legal move
	l.bumpStep(1)
	l.saveStep("a")
	l.moveStep(0, 1) // the bag to b, with what it holds
	l.moveStep(1, 1)
	l.saveStep("b") // saved the destination first, not the source: a crash here duplicates
	l.restartStep()
	l.saveStep("a") // refused, not loaded
	l.loadStep("a")
	l.loadStep("b") // the second copy is skipped
	l.corruptStep("b")
	l.restartStep()
	l.loadStep("b")
	l.saveStep("b")
	l.destroyStep(0)
	l.expect("badsave", "true")
	if l.bad != "" {
		t.Fatal(l.bad)
	}
	for what, n := range map[string]int64{"dup": omTally.dup.Load(), "corrupt": omTally.corrupt.Load(), "noready": omTally.noready.Load()} {
		if n == 0 {
			t.Errorf("the scenario never reached %s", what)
		}
	}
}
