package laws_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// docHost is a libHost that keeps saved documents and queues loads.
type docHost struct {
	libHost
	docs  map[string]string
	loads []func() error
}

func (h *docHost) Save(key string, data []byte) error { h.docs[key] = string(data); return nil }
func (h *docHost) List(prefix string, fn func([]string, error) error) error {
	h.loads = append(h.loads, func() error {
		keys := []string{}
		for k := range h.docs {
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		return fn(keys, nil)
	})
	return nil
}
func (h *docHost) Load(key string, fn func([]byte, bool, error) error) error {
	h.loads = append(h.loads, func() error { d, ok := h.docs[key]; return fn([]byte(d), ok, nil) })
	return nil
}

// A tiny lib with the same policy as lib/master.lua: only lode/std/player.lua may use
// "player/" keys. Two files try every key: the player file and a builder's file.
var protectLib = map[string]string{
	"master.lua": `local M = {}
function M:create() self.who = {player = clone_object("lode/std/player"), evil = clone_object("domains/evil")} end
function M:connect(id) end
function M:disconnect(id) end
function M:heartbeat() end
local function ok(caller, key) if key:find("^player/") then return caller == "lode/std/player.lua" end return true end
function M:valid_save(caller, key) return ok(caller, key) end
function M:valid_restore(caller, key) return ok(caller, key) end
function M:valid_list(caller, prefix)
  local hits = ("player/"):sub(1, #prefix) == prefix or prefix:find("^player/")
  return not hits or caller == "lode/std/player.lua"
end
function M:listed(prefix, keys, err) send(1, "list " .. prefix .. " " .. table.concat(keys, ",") .. ";") end
function M:got(key, data, err) send(1, "got " .. key .. " " .. tostring(data and data.n) .. ";") end
function M:input(id, line)
  local op, who, key, n = line:match("^(%S+) (%S+) (%S+) (%S+)$")
  local obj = self.who[who]
  local done, err = pcall(obj[op], obj, key, tonumber(n), self)
  send(id, done and "ok;" or "denied;")
end
return M`,
	"lode/std/player.lua": `local P = {}; function P:list(k, n, m) list_objects(k, m, "listed") end; function P:save(k, n) save_object(k, {n = n}) end; function P:load(k, n, m) restore_object(k, m, "got") end; return P`,
	"domains/evil.lua":    `local E = {}; function E:list(k, n, m) list_objects(k, m, "listed") end; function E:save(k, n) save_object(k, {n = n}) end; function E:load(k, n, m) restore_object(k, m, "got") end; return E`,
}

// ProtectionLaw: whatever sequence of saves and loads the player file and a
// builder's file attempt, only the allowed ones happen. The builder never
// changes or reads a "player/" key, and nobody is refused a key outside it.
type ProtectionLaw struct {
	dir    string
	rt     *luart.Runtime
	host   *docHost
	docs   map[string]string // what the model says is saved
	expect strings.Builder   // what the lib should have said
}

func (l *ProtectionLaw) Given() (err error) {
	if l.dir, err = os.MkdirTemp("", "protect"); err != nil {
		return err
	}
	for name, src := range protectLib {
		p := filepath.Join(l.dir, name)
		if err = os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err = os.WriteFile(p, []byte(src), 0o644); err != nil {
			return err
		}
	}
	l.host = &docHost{libHost: libHost{sent: map[vm.ConnID]string{}}, docs: map[string]string{}}
	l.docs = map[string]string{}
	l.expect.Reset()
	l.rt, err = luart.New(luart.Config{LibDir: l.dir}, l.host)
	return err
}

func (l *ProtectionLaw) AfterRun() error {
	if l.rt != nil {
		l.rt.Close()
	}
	return os.RemoveAll(l.dir)
}

// deliver runs the finished loads and listings, as the loop would after the apply.
func (l *ProtectionLaw) deliver() error {
	loads := l.host.loads
	l.host.loads = nil
	for _, f := range loads {
		if err := f(); err != nil {
			return err
		}
	}
	return nil
}

func (l *ProtectionLaw) Actions() []lexlegis.ActionDef {
	in := lexlegis.Inputs{
		lexlegis.In("who", gen.Choice([]string{"evil", "player"})),
		lexlegis.In("key", gen.Choice([]string{"notes/ann", "player/ann", "player/bob", "x"})),
		lexlegis.In("n", gen.Int(0, 99)),
	}
	allowed := func(who, key string) bool { return !strings.HasPrefix(key, "player/") || who == "player" }
	return []lexlegis.ActionDef{
		lexlegis.Action("save", in, func(who, key string, n int) error {
			if allowed(who, key) {
				l.docs[key] = fmt.Sprintf(`{"n":%d}`, n)
				l.expect.WriteString("ok;")
			} else {
				l.expect.WriteString("denied;")
			}
			return l.rt.Input(1, fmt.Sprintf("save %s %s %d", who, key, n))
		}),
		lexlegis.Action("list", lexlegis.Inputs{
			lexlegis.In("who", gen.Choice([]string{"evil", "player"})),
			lexlegis.In("prefix", gen.Choice([]string{"p", "player/", "player/a", "notes/", "x", "zz"})),
		}, func(who, prefix string) error {
			// A prefix is hidden if it could match a player key.
			hidden := strings.HasPrefix("player/", prefix) || strings.HasPrefix(prefix, "player/")
			cmd := fmt.Sprintf("list %s %s 0", who, prefix)
			if hidden && who != "player" {
				l.expect.WriteString("denied;")
				return l.rt.Input(1, cmd)
			}
			l.expect.WriteString("ok;")
			if err := l.rt.Input(1, cmd); err != nil {
				return err
			}
			var keys []string
			for k := range l.docs {
				if strings.HasPrefix(k, prefix) {
					keys = append(keys, k)
				}
			}
			slices.Sort(keys)
			l.expect.WriteString("list " + prefix + " " + strings.Join(keys, ",") + ";")
			return l.deliver()
		}),
		lexlegis.Action("load", in, func(who, key string, n int) error {
			if !allowed(who, key) {
				l.expect.WriteString("denied;")
				return l.rt.Input(1, fmt.Sprintf("load %s %s %d", who, key, n))
			}
			l.expect.WriteString("ok;")
			if err := l.rt.Input(1, fmt.Sprintf("load %s %s %d", who, key, n)); err != nil {
				return err
			}
			want := "nil"
			if d, ok := l.docs[key]; ok {
				want = strings.TrimSuffix(strings.TrimPrefix(d, `{"n":`), "}")
			}
			l.expect.WriteString("got " + key + " " + want + ";")
			return l.deliver()
		}),
	}
}

func (l *ProtectionLaw) Check(c *lexlegis.C) {
	c.Verify(maps.Equal(l.host.docs, l.docs), "saved %v, model says %v", l.host.docs, l.docs)
	c.Verify(l.host.sent[1] == l.expect.String(), "lib said %q, model says %q", l.host.sent[1], l.expect.String())
}

func (*ProtectionLaw) Runs() int       { return 100 } // each run loads a Lua lib
func (*ProtectionLaw) MaxActions() int { return 12 }

func TestProtectionLaw(t *testing.T) {
	lexlegis.Run(t, func() *ProtectionLaw { return &ProtectionLaw{} })
}

// KeyLaw: CheckKey accepts exactly the keys the documented grammar describes,
// whatever pieces are glued together.
type KeyLaw struct {
	key string
	bad string
}

var keyGrammar = regexp.MustCompile(`^[a-z0-9_-]+(/[a-z0-9_-]+)*$`)

func (l *KeyLaw) Given() error { l.key, l.bad = "", ""; return nil }

func (l *KeyLaw) Actions() []lexlegis.ActionDef {
	pieces := []string{"a", "z", "0", "9", "_", "-", "/", "//", "A", "Z", " ", ".", "..", "é", "\x00", "\n", strings.Repeat("a", 60)}
	return []lexlegis.ActionDef{
		lexlegis.Action("append", lexlegis.Inputs{lexlegis.In("piece", gen.Choice(pieces))}, func(p string) {
			l.key += p
			want := keyGrammar.MatchString(l.key) && len(l.key) <= store.MaxKey
			if got := store.CheckKey(l.key) == nil; got != want {
				l.bad = fmt.Sprintf("CheckKey(%q) accepted=%v, grammar says %v", l.key, got, want)
			}
		}),
	}
}

func (l *KeyLaw) Check(c *lexlegis.C) { c.Verify(l.bad == "", "%s", l.bad) }

func (*KeyLaw) MaxActions() int { return 20 }

func TestKeyLaw(t *testing.T) {
	lexlegis.Run(t, func() *KeyLaw { return &KeyLaw{} })
}
