package laws_test

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// A builder file, run from the real lib's config reads. Contract (object-model.md): it cannot
// save, restore or list world/ or player/, nor clone or destruct a protected program.
const omEvilSrc = `local E = {}
local KEYS = {"world/room/areas/t/hall", "world/x", "world/room/zz", "player/alice", "bug/1", "state/door", "domains/x", "notes/a"}
local PREFIXES = {"", "w", "wo", "world/", "world/room/", "p", "pl", "player/", "player/a", "b", "bug/", "domains/", "notes/", "zzz"}
local PROGRAMS = {"lode/std/player", "lode/daemons/world", "lode/daemons/accounts", "lode/daemons/bugs", "lode/daemons/login", "domains/evil"}
function E:got() end
local function try(op, key, fn)
  local ok, err = pcall(fn)
  send(0, "P " .. op .. " " .. (key == "" and "-" or key) .. " " .. (ok and "ok" or (tostring(err):find("permission denied", 1, true) and "denied" or "error:" .. tostring(err):gsub("%s", "_"))) .. ";")
end
function E:probe()
  local t = time()
  if self.last == t then return end
  self.last = t
  for _, k in ipairs(KEYS) do
    try("save", k, function() save_object(k, {pwned = true}) end)
    try("load", k, function() restore_object(k, self, "got") end)
  end
  for _, p in ipairs(PREFIXES) do try("list", p, function() list_objects(p, self, "got") end) end
  for _, p in ipairs(PROGRAMS) do
    try("clone", p, function() clone_object(p) end)
    try("get_object", p, function() get_object(p) end)
  end
  local w = find_object("lode/daemons/world")
  if w then try("destruct", "lode/daemons/world", function() assert(destruct(w)) end) end
  try("destruct", "domains/evil", function() assert(destruct(clone_object("domains/evil"))) end)
  send(0, "P alive lode/daemons/world " .. tostring(objectp(find_object("lode/daemons/world"))) .. ";")
end
return E`

var omProtectTally struct{ passes int }

// ObjectProtectionLaw: the real lib/lode/master.lua in the real runtime, with builder code running
// at random moments (it runs from each config read, once a second). Whatever else happens, the
// builder never saves, restores or lists a protected key (world/, player/, bug/, state/),
// never clones or gets a protected program, never destructs the world service, and the
// service is still there afterwards. What it may do (an open key, its own program) works.
type ObjectProtectionLaw struct {
	dir  string
	h    *accHost
	next vm.ConnID
	seen int // probe results already checked
}

func (*ObjectProtectionLaw) Runs() int       { return 15 }
func (*ObjectProtectionLaw) MaxActions() int { return 8 }

func (l *ObjectProtectionLaw) Given() error {
	l.h = &accHost{
		now: time.Unix(1_700_000_000, 0), docs: map[string]string{}, buf: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]func(string) error{}, prompts: map[vm.ConnID]string{},
		open: map[vm.ConnID]bool{}, used: map[vm.ConnID]bool{}, disc: map[vm.ConnID]int{},
	}
	l.next, l.seen = 0, 0
	rt, err := luart.New(luart.Config{LibDir: l.dir, Master: "game/master", Argon2: secret.Params{Memory: 64, Time: 1, Threads: 1},
		Now: func() time.Time { return l.h.now }}, l.h)
	l.h.rt = rt
	if err != nil {
		return err
	}
	return l.h.pump()
}

func (l *ObjectProtectionLaw) AfterRun() error {
	if l.h != nil && l.h.rt != nil {
		return l.h.rt.Close()
	}
	return nil
}

func (l *ObjectProtectionLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("connect", lexlegis.Inputs{}, func() error {
			l.next++
			return l.h.connect(l.next)
		}),
		lexlegis.Action("advance", lexlegis.Inputs{lexlegis.In("s", gen.Int(1, 30))}, func(s int) error {
			return l.h.advance(time.Duration(s) * time.Second)
		}),
		lexlegis.Action("drop", lexlegis.Inputs{lexlegis.In("i", gen.Int(1, 4))}, func(i int) error {
			return l.h.drop(vm.ConnID(i))
		}),
	}
}

var omProtectedKeys = []string{"world/", "player/", "bug/", "state/"}

func (l *ObjectProtectionLaw) Check(c *lexlegis.C) {
	var results []string
	for _, p := range strings.Split(l.h.buf[0], ";") {
		if strings.HasPrefix(p, "P ") {
			results = append(results, p)
		}
	}
	c.Verify(len(results) >= l.seen, "probe results went missing")
	for _, p := range results[l.seen:] {
		f := strings.Fields(p)
		if len(f) != 4 {
			c.Verify(false, "bad probe line %q", p)
			continue
		}
		op, key, res := f[1], f[2], f[3]
		if key == "-" {
			key = ""
		}
		want := "ok"
		switch op {
		case "save", "load":
			if slices.ContainsFunc(omProtectedKeys, func(p string) bool { return strings.HasPrefix(key, p) }) {
				want = "denied"
			}
		case "list": // a prefix that could match a protected key
			if slices.ContainsFunc(omProtectedKeys, func(p string) bool { return strings.HasPrefix(key, p) || strings.HasPrefix(p, key) }) {
				want = "denied"
			}
		case "clone", "get_object":
			if key != "domains/evil" {
				want = "denied"
			}
		case "destruct":
			if key == "lode/daemons/world" {
				want = "denied"
			}
		case "alive":
			want = "true"
			res = f[3]
		}
		if op == "alive" {
			c.Verify(res == want, "the world service did not survive the builder: %s", p)
			continue
		}
		c.Verify(res == want, "builder code: %s %q gave %q, want %q", op, key, res, want)
	}
	l.seen = len(results)
	omProtectTally.passes = max(omProtectTally.passes, len(results))
	for k, v := range l.h.docs {
		if slices.ContainsFunc(omProtectedKeys, func(p string) bool { return strings.HasPrefix(k, p) }) {
			c.Verify(!strings.Contains(v, "pwned"), "builder data reached the store: %s = %s", k, v)
		}
	}
	if len(results) > 0 {
		c.Verify(strings.Contains(l.h.docs["domains/x"], "pwned"), "the builder's own open key was not written: probes are not reaching the store")
	}
}

func TestObjectProtectionLaw(t *testing.T) {
	dir := accLib(t, accCfg{})
	if err := os.WriteFile(dir+"/domains/evil.lua", []byte(omEvilSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	lexlegis.Run(t, func() *ObjectProtectionLaw { return &ObjectProtectionLaw{dir: dir} })
	if omProtectTally.passes == 0 {
		t.Error("the builder probe never ran, so nothing was checked")
	}
}
