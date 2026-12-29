package luart

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// omProgs are small programs the object-model tests use.
var omProgs = map[string]string{
	"thing.lua": `local C = {}
function C:create() self.name = "thing" end
function C:remove() removed = (removed or 0) + 1 end
return C`,
	"bad.lua":    `local C = {} function C:create() self.x = 1 error("boom") end return C`,
	"room.lua":   `local C = {} function C:create() self.n = 0 end return C`,
	"loopa.lua":  `local C = {} function C:create() get_object("loopb") end return C`,
	"loopb.lua":  `local C = {} function C:create() get_object("loopa") end return C`,
	"broken.lua": `local C = {} function C:remove() error("remove failed") end return C`,
	"deep.lua":   `local C = {} function C:create() clone_object("deep") end return C`,
	"spin.lua":   `local C = {} function C:remove() destruct(self) end return C`,
}

// omRun builds a runtime whose master has the given methods, runs the method called
// cmd and returns what the master said with say().
func omRun(t *testing.T, cfg Config, master, cmd string) (*Runtime, *recorder, string) { // returns the lib dir
	t.Helper()
	files := map[string]string{"master.lua": masterWith(master)}
	for k, v := range omProgs {
		files[k] = v
	}
	dir := t.TempDir()
	for name, src := range files {
		write(t, dir, name, src)
	}
	cfg.LibDir = dir
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, err := New(cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	if cmd != "" {
		if err := rt.Input(1, cmd); err != nil {
			t.Fatal(cmd, err)
		}
	}
	return rt, h, dir
}

// omGot is omRun's output for cmd.
func omGot(t *testing.T, cfg Config, master, cmd string) string {
	t.Helper()
	_, h, _ := omRun(t, cfg, master, cmd)
	return h.sent[1]
}

func omWant(t *testing.T, master, cmd, want string) {
	t.Helper()
	if got := omGot(t, Config{}, master, cmd); got != want {
		t.Errorf("%s:\n got  %q\n want %q", cmd, got, want)
	}
}

func TestObjectSingletonAndCreateFailure(t *testing.T) {
	omWant(t, `function M:t()
  local a, b = get_object("room"), get_object("room")
  local c = clone_object("room")
  self:say(a == b, c == a, find_object("room") == a, find_object("thing"), object_name(a), object_name(c):match("^room#%d+$") ~= nil)
  local ok, err = pcall(get_object, "bad")
  self:say(ok, tostring(err):match("boom") ~= nil, find_object("bad"), select(2, pcall(get_object, "bad")) ~= nil)
  self:say(select(2, pcall(clone_object, "master")):match("the master cannot be cloned") ~= nil)
  local ok, err = pcall(get_object, "loopa")
  self:say(ok, tostring(err):match("blueprint cycle: loopa %-> loopb %-> loopa") ~= nil, find_object("loopa"))
end`, "t", "true|false|true|nil|room|true;false|true|nil|true;true;false|true|nil;")
}

func TestObjectpAndForgeries(t *testing.T) {
	omWant(t, `local function why(...) local ok, err = pcall(...) return ok, tostring(err):match("%(([^()]*)%)$") end
function M:t()
  local o = clone_object("thing")
  local forged = setmetatable({}, getmetatable(o))
  self:say(objectp(o), objectp(forged), objectp(getmetatable(o)), objectp(5), objectp(nil), objectp("x"), object_path(forged), object_maker(o))
  self:say(why(call_out, forged, "create", 1))
  self:say(why(bind_connection, 1, forged))
  self:say(why(move_object, forged, nil))
  self:say(why(environment, forged))
  self:say(why(remove_call_outs, {}))
  self:say(destruct(forged), destruct(5), destruct(nil))
end`, "t", "true|false|false|false|false|false|nil|master.lua;"+"false|live object expected;false|live object expected;false|live object expected;false|live object expected;false|live object expected;false|false|false;")
}

func TestMoveObject(t *testing.T) {
	omWant(t, `
local function names(t) local s = {} for i, o in ipairs(t) do s[i] = o.name end return table.concat(s, ",") end
local function why(...) local ok, err = pcall(...) return ok, tostring(err):match("%(([^()]*)%)$") end
function M:t()
  local a, b, c = clone_object("thing"), clone_object("thing"), clone_object("thing")
  a.name, b.name, c.name = "a", "b", "c"
  self:say(move_object(b, a), move_object(c, a), environment(b) == a, names(all_inventory(a)))
  local inv = all_inventory(a); inv[1] = nil
  self:say(names(all_inventory(a)), move_object(b, a), names(all_inventory(a)))
  self:say(move_object(a, a)); self:say(move_object(a, b)); self:say(move_object(a, c))
  self:say(names(all_inventory(a)), environment(a))
  self:say(move_object(c, nil), environment(c), names(all_inventory(a)))
  self:say(why(move_object, a, 5))
  self:say(why(move_object, self, a))
end`, "t", "true|true|true|b,c;b,c|true|b,c;false|loop;false|loop;false|loop;b,c|nil;true|nil|b;"+
		"false|live object expected;false|the master cannot be moved;")
}

func TestMoveObjectLimits(t *testing.T) {
	got := omGot(t, Config{MaxContents: 2}, `function M:t()
  local box = clone_object("thing")
  local a, b, c = clone_object("thing"), clone_object("thing"), clone_object("thing")
  self:say(move_object(a, box), move_object(b, box), move_object(c, box))
  self:say(#all_inventory(box), environment(c))
  local top = clone_object("thing")
  local cur = top
  for i = 1, 15 do local n = clone_object("thing"); assert(move_object(n, cur)); cur = n end
  local extra = clone_object("thing")
  self:say(move_object(extra, cur))              -- depth 16 is the most
  self:say(move_object(clone_object("thing"), extra))
  -- a subtree that would end up too deep is refused as a whole
  local sub, leaf = clone_object("thing"), clone_object("thing")
  move_object(leaf, sub)
  self:say(move_object(sub, cur))
end`, "t")
	want := "true|true|false|full;2|nil;true;false|deep;false|deep;"
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestDestruct(t *testing.T) {
	omWant(t, `
local function names(t) local s = {} for i, o in ipairs(t) do s[i] = o.name end return table.concat(s, ",") end
function M:t()
  local room, box, x, y = clone_object("thing"), clone_object("thing"), clone_object("thing"), clone_object("thing")
  room.name, box.name, x.name, y.name = "room", "box", "x", "y"
  move_object(box, room); move_object(x, box); move_object(y, box)
  local h = call_out(box, "create", 5)
  local name = object_name(box)
  self:say(destruct(box), objectp(box), names(all_inventory(room)), environment(x) == room, removed)
  local function pc(...) local ok, err = pcall(...) return ok, (tostring(err):gsub("^master%.lua:%d+: ", "")) end
  self:say(pc(function() return box.name end))
  self:say(pc(function() box.name = 1 end))
  self:say(tostring(box) == "<destructed " .. name .. ">", pc(setmetatable, box, {}))
  self:say(destruct(box), object_path(box), object_name(box) == name, objectp(box))
  self:say(remove_call_out(h), pc(call_out, box, "create", 1))
  self:say(destruct(room), environment(x), objectp(x), x.name)
  self:say(pc(destruct, self))
end`, "t", "true|false|x,y|true|1;"+
		"false|destructed object thing#3;"+
		"false|destructed object thing#3;"+
		"true|false|cannot change a protected metatable;"+
		"false|thing|true|false;"+
		"false|false|bad argument #1 to (anonymous) (live object expected);"+
		"true|nil|true|x;"+
		"false|destruct: the master cannot be destructed;")
}

func TestDestructRemoveBehaviour(t *testing.T) {
	omWant(t, `function M:t()
  local a, b = clone_object("broken"), clone_object("spin")
  self:say(destruct(a), objectp(a))   -- remove() errors: still destroyed
  self:say(destruct(b), objectp(b))   -- destruct(self) inside remove: false, not recursion
  local c = clone_object("thing")
  local p = clone_object("thing")
  move_object(p, c)
  c.remove = function() self:say("remove", environment(p) == c, #all_inventory(c)) end
  destruct(c)
end`, "t", "true|false;true|false;remove|true|1;")
}

func TestDestructReleasesCallOutsAndConnection(t *testing.T) {
	rt, h, _ := omRun(t, Config{}, `
function M:go() self.o = clone_object("thing"); call_out(self.o, "create", 1); call_out(self.o, "create", 2); bind_connection(7, self.o)
  self:say(remove_call_outs(self.o) == 2); call_out(self.o, "create", 1) end
function M:kill() destruct(self.o) end`, "go")
	if got := h.sent[1]; got != "true;" {
		t.Fatalf("got %q", got)
	}
	if len(rt.bound) != 1 {
		t.Fatalf("bound %d before destruct", len(rt.bound))
	}
	if err := rt.Input(1, "kill"); err != nil {
		t.Fatal(err)
	}
	if len(rt.bound) != 0 || len(rt.pending) != 0 {
		t.Errorf("bound %d, pending %d after destruct", len(rt.bound), len(rt.pending))
	}
	if !h.removed[3] || !h.removed[1] || !h.removed[2] {
		t.Errorf("removed calls: %v", h.removed)
	}
	// a late call_out for the dead object is dropped without an error
	if err := h.outs[2](); err != nil {
		t.Errorf("late call_out: %v", err)
	}
}

func TestCallOutLimits(t *testing.T) {
	got := omGot(t, Config{}, `function M:t()
  local o = clone_object("thing")
  local n = 0
  for i = 1, 300 do if pcall(call_out, o, "create", 1) then n = n + 1 end end
  self:say(n, select(2, pcall(call_out, o, "create", 1)):match("too many pending call_outs") ~= nil)
end`, "t")
	if got != "256|true;" {
		t.Errorf("got %q", got)
	}
}

func TestValidCloneHook(t *testing.T) {
	omWant(t, `
function M:valid_clone(caller, path) if self.deny then return path ~= "thing" end return true end
function M:t()
  self:say(objectp(clone_object("thing")), objectp(get_object("room")))
  self.deny = true
  local ok, err = pcall(clone_object, "thing"); self:say(ok, tostring(err):match("permission denied") ~= nil)
  local ok, err = pcall(get_object, "room"); self:say(ok, tostring(err):match("permission denied") ~= nil)
  self.deny = false
  self.valid_clone = function() error("hook broke") end
  local ok, err = pcall(clone_object, "thing"); self:say(ok, tostring(err):match("denied: valid_clone failed") ~= nil)
  self.valid_clone = function() return "yes" end
  local ok, err = pcall(clone_object, "thing"); self:say(ok, tostring(err):match("permission denied for") ~= nil)
  self.valid_clone = function() clone_object("thing") return true end
  local ok, err = pcall(clone_object, "thing"); self:say(ok, tostring(err):match("denied: valid_clone failed") ~= nil) -- the hook itself was refused
  self.valid_clone = nil
  self:say(objectp(clone_object("thing")))
end`, "t", "true|true;false|true;true|false;false|true;false|true;false|true;true;")
}

func TestValidDestructHook(t *testing.T) {
	omWant(t, `
function M:t()
  local o = clone_object("thing")
  self.valid_destruct = function(s, caller, obj) self:say(caller, object_path(obj)) return nil end
  local ok, err = pcall(destruct, o); self:say(ok, objectp(o), tostring(err):match("permission denied") ~= nil)
  self.valid_destruct = function() error("hook broke") end
  self:say(pcall(destruct, o) == false, objectp(o))
  self.valid_destruct = function(s, c, obj) move_object(obj, nil) return true end
  local ok, err = pcall(destruct, o); self:say(ok, tostring(err):match("denied: valid_destruct failed") ~= nil); self:say(objectp(o))
  self.valid_destruct = function() return true end
  self:say(destruct(o), objectp(o))
end`, "t", "master.lua|thing;false|true|true;true|true;false|true;true;true|false;")
}

func TestSaveAndGMCPRefuseObjects(t *testing.T) {
	omWant(t, `function M:t()
  local o = clone_object("thing")
  local ok, err = pcall(save_object, "notes/x", {name = "a", items = {1, o}})
  self:say(ok, tostring(err):match("value%.items%[2%] is an object; save its path or id") ~= nil)
  local ok, err = pcall(gmcp, 1, "Char.Items", {held = {slot = o}})
  self:say(ok, tostring(err):match("value%.held%.slot is an object") ~= nil)
  self:say(pcall(save_object, "notes/x", {path = object_path(o)}))
end`, "t", "false|true;false|true;true;")
}

func TestObjectCapAndGC(t *testing.T) {
	got := omGot(t, Config{MaxObjects: 8}, `function M:t()
  self.keep = {}
  local n = 0
  for i = 1, 20 do
    local ok, err = pcall(clone_object, "thing")
    if ok then self.keep[#self.keep + 1] = err; n = n + 1 else self:say(n, err); return end
  end
end`, "t")
	// master and its own count toward the cap: 1 master + 7 clones
	if !strings.HasPrefix(got, "7|") || !strings.Contains(got, "too many objects (8); most are thing") {
		t.Errorf("got %q", got)
	}

	rt, _, _ := omRun(t, Config{}, `function M:t() for i = 1, 300 do clone_object("thing") end end`, "t")
	for range 100 {
		runtime.GC()
		time.Sleep(5 * time.Millisecond) // cleanups run on their own goroutine
		if n, _ := rt.objs.count(); n < 100 {
			return
		}
	}
	n, _ := rt.objs.count()
	t.Errorf("%d objects still counted after dropping 300 clones", n)
}

func TestNestingLimit(t *testing.T) {
	got := omGot(t, Config{}, `function M:t() self:say(select(2, pcall(clone_object, "deep")):match("apply nesting too deep") ~= nil) end`, "t")
	if got != "true;" {
		t.Errorf("got %q", got)
	}
}

func TestHasProgramAndUpdateKeepsIdentity(t *testing.T) {
	rt, _, dir := omRun(t, Config{}, `function M:t()
  self:say(has_program("thing"), has_program("/thing.lua"), has_program("nope"), has_program("../x"), has_program(""))
  self.r = get_object("room"); self.r.n = 5
end
function M:u() self:say(self.r == get_object("room"), self.r.n, self.r.extra and self.r:extra()) end`, "t")
	write(t, dir, "room.lua", `local C = {} function C:extra() return "new" end return C`)
	if err := rt.Reload("room"); err != nil {
		t.Fatal(err)
	}
	if err := rt.Input(1, "u"); err != nil {
		t.Fatal(err)
	}
	if got := rt.host.(*recorder).sent[1]; got != "true|true|false|false|false;true|5|new;" {
		t.Errorf("got %q", got)
	}
}

// The per-file environment: a global written in one file does not appear in another.
func TestPreludeFileEnvironment(t *testing.T) {
	files := map[string]string{
		"master.lua": masterWith(`
function M:prelude(path) if path == "plain" then return nil end return {here = path} end
function M:t() self:say(get_object("a").seen, get_object("b").seen, leak, get_object("plain").seen) end`),
		"a.lua":     `leak = "from a" return {create = function(self) self.seen = here .. "/" .. tostring(leak) .. "/" .. type(clone_object) end}`,
		"b.lua":     `return {create = function(self) self.seen = here .. "/" .. tostring(leak) end}`,
		"plain.lua": `plainglobal = 1 return {create = function(self) self.seen = tostring(here) .. tostring(plainglobal) end}`,
	}
	rt, h, _ := newRT(t, files, time.Second)
	if err := rt.Input(1, "t"); err != nil {
		t.Fatal(err)
	}
	if got, want := h.sent[1], "a/from a/function|b/nil|nil|nil1;"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestPreludeRejectsMetatable(t *testing.T) {
	files := map[string]string{
		"master.lua": masterWith(`function M:prelude(path) return setmetatable({}, {}) end
function M:t() self:say(select(2, pcall(get_object, "a"))) end`),
		"a.lua": `return {}`,
	}
	rt, h, _ := newRT(t, files, time.Second)
	if err := rt.Input(1, "t"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.sent[1], "must return a plain table or nil") {
		t.Errorf("got %q", h.sent[1])
	}
}

func TestCallbackToDeadObjectDropped(t *testing.T) {
	rt, h, _ := omRun(t, Config{}, `function M:t()
  local o = clone_object("thing")
  o.got = function() send(1, "called;") end
  restore_object("notes/zz", o, "got")
  destruct(o)
end`, "t")
	if err := h.flush(); err != nil {
		t.Fatal(err)
	}
	if h.sent[1] != "" {
		t.Errorf("a dead object was called: %q", h.sent[1])
	}
	_ = rt
}
