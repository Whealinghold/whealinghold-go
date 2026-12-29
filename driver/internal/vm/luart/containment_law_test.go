package luart

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// ContainmentLaw: random clone, destruct, move (to nowhere, to itself, into its own
// descendants, onto a dead object), chains and call_outs, against a parent-map model.
// After every step environment() and all_inventory() equal the model, an object is in at
// most one inventory, there are no cycles, a failed move changes nothing, a dead object
// is in no inventory, has no call_outs and raises on use, and the driver's pending
// call_out count equals the model's.
type ContainmentLaw struct {
	rt   *Runtime
	dir  string
	h    *recorder
	n    int
	env  []int   // model: container slot, 0 for none (slots count from 1)
	inv  [][]int // model: contents in arrival order
	dead []bool
	outs []int // model: pending call_outs per slot
}

const lawMaxSlots = 24

const containmentMaster = `local M = {}
function M:create() self.o = {} ; self.at = {} end
function M:connect() end
function M:disconnect() end
function M:heartbeat() end
function M:input(id, line)
  local op, a, b = line:match("^(%S+)%s*(%S*)%s*(%S*)$")
  a, b = tonumber(a), tonumber(b)
  local r
  if op == "clone" then
    local o = clone_object("thing"); self.o[#self.o + 1] = o; self.at[o] = #self.o; r = "ok"
  elseif op == "move" then
    local dest = b ~= 0 and self.o[b] or nil
    local ok, why = pcall(move_object, self.o[a], dest)
    r = ok and tostring(why == true) or "raise"
    if ok and why == false then r = "false" end
  elseif op == "destruct" then
    local ok, v = pcall(destruct, self.o[a]); r = ok and tostring(v) or "raise"
  elseif op == "call" then
    r = tostring((pcall(call_out, self.o[a], "create", 100)))
  elseif op == "uncall" then
    local ok, v = pcall(remove_call_outs, self.o[a]); r = ok and tostring(v) or "raise"
  elseif op == "dump" then
    local t = {}
    for i, o in ipairs(self.o) do
      if objectp(o) then
        local e = environment(o)
        local inv = {}
        for _, c in ipairs(all_inventory(o)) do inv[#inv + 1] = self.at[c] end
        t[#t + 1] = i .. ":" .. (e and self.at[e] or 0) .. ":" .. table.concat(inv, ",")
      else
        t[#t + 1] = i .. ":dead:" .. tostring((pcall(function() return o.name end)))
      end
    end
    r = table.concat(t, " ")
  end
  send(1, r .. "\n")
end
return M`

func (l *ContainmentLaw) Runs() int { return 30 }

func (l *ContainmentLaw) Given() error {
	if l.rt != nil {
		l.rt.Close()
		os.RemoveAll(l.dir)
	}
	dir, err := os.MkdirTemp("", "containment")
	if err != nil {
		return err
	}
	l.dir = dir
	for name, src := range map[string]string{"master.lua": containmentMaster, "thing.lua": `return {create = function() end}`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			return err
		}
	}
	l.h = &recorder{sent: map[vm.ConnID]string{}}
	l.rt, err = New(Config{LibDir: dir}, l.h)
	l.n = 0
	l.env, l.inv, l.dead, l.outs = []int{0}, [][]int{nil}, []bool{true}, []int{0}
	return err
}

// ask runs one master command and returns its one-line answer.
func (l *ContainmentLaw) ask(cmd string) string {
	l.h.sent[1] = ""
	if err := l.rt.Input(1, cmd); err != nil {
		panic(fmt.Sprintf("%s: %v", cmd, err))
	}
	return strings.TrimSuffix(l.h.sent[1], "\n")
}

func (l *ContainmentLaw) depth(s int) int {
	d := 0
	for e := l.env[s]; e != 0; e = l.env[e] {
		d++
	}
	return d
}

func (l *ContainmentLaw) height(s int) int {
	h := 0
	for _, c := range l.inv[s] {
		h = max(h, 1+l.height(c))
	}
	return h
}

func (l *ContainmentLaw) unlink(s int) {
	if e := l.env[s]; e != 0 {
		for i, c := range l.inv[e] {
			if c == s {
				l.inv[e] = append(l.inv[e][:i:i], l.inv[e][i+1:]...)
				break
			}
		}
	}
	l.env[s] = 0
}

// move is the model of move_object: the answer the master reports.
func (l *ContainmentLaw) move(s, dest int) string {
	if l.dead[s] || (dest != 0 && l.dead[dest]) {
		return "raise"
	}
	if dest == l.env[s] {
		return "true"
	}
	for e := dest; e != 0; e = l.env[e] {
		if e == s {
			return "false"
		}
	}
	if dest != 0 && l.depth(dest)+1+l.height(s) > maxDepth {
		return "false"
	}
	l.unlink(s)
	if dest != 0 {
		l.env[s] = dest
		l.inv[dest] = append(l.inv[dest], s)
	}
	return "true"
}

func (l *ContainmentLaw) Actions() []lexlegis.ActionDef {
	slot := lexlegis.In("slot", gen.Int(1, lawMaxSlots))
	dest := lexlegis.In("dest", gen.Int(0, lawMaxSlots)) // 0 is nowhere
	known := func(s int) bool { return s <= l.n }
	return []lexlegis.ActionDef{
		lexlegis.Action("clone", lexlegis.Inputs{}, func() {
			if l.n >= lawMaxSlots {
				return
			}
			if got := l.ask("clone"); got != "ok" {
				panic("clone: " + got)
			}
			l.n++
			l.env, l.inv, l.dead, l.outs = append(l.env, 0), append(l.inv, nil), append(l.dead, false), append(l.outs, 0)
		}),
		lexlegis.Action("move", lexlegis.Inputs{slot, dest}, func(s, d int) {
			if !known(s) || (d != 0 && !known(d)) {
				return
			}
			if got, want := l.ask(fmt.Sprintf("move %d %d", s, d)), l.move(s, d); got != want {
				panic(fmt.Sprintf("move %d -> %d: driver %s, model %s", s, d, got, want))
			}
		}),
		// chain builds deep nests so the depth cap is reached.
		lexlegis.Action("chain", lexlegis.Inputs{}, func() {
			for s := 2; s <= l.n; s++ {
				if got, want := l.ask(fmt.Sprintf("move %d %d", s, s-1)), l.move(s, s-1); got != want {
					panic(fmt.Sprintf("chain move %d: driver %s, model %s", s, got, want))
				}
			}
		}),
		lexlegis.Action("destruct", lexlegis.Inputs{slot}, func(s int) {
			if !known(s) {
				return
			}
			want := "false"
			if !l.dead[s] {
				want = "true"
				env := l.env[s]
				l.unlink(s)
				for _, c := range l.inv[s] {
					l.env[c] = env
					if env != 0 {
						l.inv[env] = append(l.inv[env], c)
					}
				}
				l.inv[s], l.dead[s], l.outs[s] = nil, true, 0
			}
			if got := l.ask(fmt.Sprintf("destruct %d", s)); got != want {
				panic(fmt.Sprintf("destruct %d: driver %s, model %s", s, got, want))
			}
		}),
		lexlegis.Action("call_out", lexlegis.Inputs{slot}, func(s int) {
			if !known(s) {
				return
			}
			want := fmt.Sprint(!l.dead[s])
			if !l.dead[s] {
				l.outs[s]++
			}
			if got := l.ask(fmt.Sprintf("call %d", s)); got != want {
				panic(fmt.Sprintf("call_out %d: driver %s, model %s", s, got, want))
			}
		}),
		lexlegis.Action("remove_call_outs", lexlegis.Inputs{slot}, func(s int) {
			if !known(s) {
				return
			}
			want := "raise"
			if !l.dead[s] {
				want, l.outs[s] = fmt.Sprint(l.outs[s]), 0
			}
			if got := l.ask(fmt.Sprintf("uncall %d", s)); got != want {
				panic(fmt.Sprintf("remove_call_outs %d: driver %s, model %s", s, got, want))
			}
		}),
	}
}

func (l *ContainmentLaw) Check(c *lexlegis.C) {
	var want []string
	pending := 0
	for s := 1; s <= l.n; s++ {
		if l.dead[s] {
			want = append(want, fmt.Sprintf("%d:dead:false", s))
			c.Verify(len(l.inv[s]) == 0 && l.outs[s] == 0, "dead slot %d keeps contents or call_outs", s)
			continue
		}
		pending += l.outs[s]
		parts := make([]string, len(l.inv[s]))
		for i, ch := range l.inv[s] {
			parts[i] = fmt.Sprint(ch)
			c.Verify(!l.dead[ch] && l.env[ch] == s, "model broken at %d", ch)
		}
		want = append(want, fmt.Sprintf("%d:%d:%s", s, l.env[s], strings.Join(parts, ",")))
		for e, n := l.env[s], 0; e != 0; e, n = l.env[e], n+1 {
			c.Verify(n <= l.n, "cycle through slot %d", s)
		}
	}
	got := l.ask("dump")
	c.Verify(got == strings.Join(want, " "), "state differs:\n driver %s\n model  %s", got, strings.Join(want, " "))
	c.Verify(len(l.rt.pending) == pending, "%d call_outs pending, model %d", len(l.rt.pending), pending)
}

func TestContainmentLaw(t *testing.T) {
	lexlegis.Run(t, func() *ContainmentLaw { return &ContainmentLaw{} })
}
