package luart

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// Saving and restoring worn state and the player's species (Phase 5, doc/contracts/object-model.md L18).

func wornFiles() map[string]string {
	f := maps.Clone(area)
	cls := func(name string, persist bool, layer string) string {
		p := ""
		if persist {
			p = "persist = true, "
		}
		return `return setmetatable({ name = "` + name + `", desc = "x", ` + p + `covers = { "head` + layer + `" } }, { __index = inherit("lode/std/item") })`
	}
	f["areas/t/helm.lua"] = cls("helm", true, "")
	f["areas/t/cap.lua"] = cls("cap", false, "@outer")
	f["game/species/torso_only.lua"] = `return { body = { "torso" } }`
	f["areas/t/wp.lua"] = `local P = {}
local function who() for _, r in ipairs({ "areas/t/hall", "areas/t/yard" }) do for _, o in ipairs(all_inventory(get_object(r))) do if o.is_player then return o end end end end
local function find(p, name) for _, o in ipairs(all_inventory(p)) do if o.name == name then return o end end end
function P:setup()
  local p = who()
  p:set_species("humanoid")
  local h = clone_object("areas/t/helm") h:move(p)
  local c = clone_object("areas/t/cap") c:move(p)
  local a, b = p:wear(h), p:wear(c)
  return tostring(a) .. tostring(b)
end
function P:state()
  local p = who()
  local h, c = find(p, "helm"), find(p, "cap")
  return tostring(p:species_name()) .. "|" .. (h and h.worn and table.concat(h.worn, ",") or "-") .. "|" .. tostring(c)
end
function P:forge()
  local h = find(who(), "helm")
  h.worn = { "Head 1" }
  return "ok"
end
function P:floor()
  local hall = get_object("areas/t/hall")
  local h = clone_object("areas/t/helm") h:move(hall) h.worn = { "head1" }
  local w = find_object("lode/daemons/world")
  w:mark_dirty(hall)
  return "ok"
end
return P`
	return f
}

func (w *world) probeS(fn string) string {
	w.t.Helper()
	// wp.lua is a second probe class; probe() is fixed to areas/t/probe, so call through a tiny shim.
	var ret string
	err := w.rt.guard(func() error {
		class, err := w.rt.load("areas/t/wp")
		if err != nil {
			return err
		}
		self := w.rt.L.NewTable()
		w.rt.L.SetMetatable(self, class)
		if err := w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(class, fn), NRet: 1, Protect: true}, self); err != nil {
			return err
		}
		ret = w.rt.L.Get(-1).String()
		w.rt.L.Pop(1)
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return ret
}

func quit(w *world) {
	w.t.Helper()
	w.line(1, "/quit")
	w.pump()
}

func TestWornSurvivesRestartAndSpeciesToo(t *testing.T) {
	w := newWorld(t, "", wornFiles())
	w.join(1, "alice", "alice", true)
	if got := w.probeS("setup"); got != "truetrue" {
		t.Fatalf("setup: %s", got)
	}
	quit(w)
	rec := w.docs["player/alice"]
	if !strings.Contains(rec, `"species":"humanoid"`) || !strings.Contains(rec, `"w":["`) || strings.Contains(rec, "areas/t/cap") {
		t.Fatalf("record: %s", rec)
	}
	w2 := restart(t, w)
	w2.join(1, "alice", "alice", false)
	got := w2.probeS("state")
	if !strings.HasPrefix(got, "humanoid|head") || !strings.HasSuffix(got, "|nil") { // the cap is gone, the helm is still worn
		t.Errorf("after restart: %s", got)
	}
}

func TestWornClearedWhenSpeciesChangedOrVanished(t *testing.T) {
	for _, sp := range []string{"torso_only", "vanished_species"} {
		w := newWorld(t, "", wornFiles())
		w.join(1, "alice", "alice", true)
		w.probeS("setup")
		quit(w)
		w.docs["player/alice"] = strings.Replace(w.docs["player/alice"], `"species":"humanoid"`, `"species":"`+sp+`"`, 1)
		w2 := restart(t, w)
		w2.join(1, "alice", "alice", false)
		got := w2.probeS("state")
		want := "torso_only|-|nil"
		if sp != "torso_only" {
			want = "nil|-|nil"
		}
		if got != want {
			t.Errorf("%s: got %s, want %s (the helm must stay in the pack, unworn)", sp, got, want)
		}
		w2.line(1, "i")
		w2.expect(1, "helm")
	}
}

func TestWornBadListIsIgnoredAndItemStillRestored(t *testing.T) {
	big := make([]string, 17)
	for i := range big {
		big[i] = "head1"
	}
	for name, bad := range map[string]any{
		"string": "head1", "empty": []string{}, "oversized": big, "non-id": []string{"Head 1"}, "number": []int{1}, "wrong slot": []string{"torso1"},
	} {
		w := newWorld(t, "", wornFiles())
		w.join(1, "alice", "alice", true)
		w.probeS("setup")
		quit(w)
		var rec map[string]any
		if err := json.Unmarshal([]byte(w.docs["player/alice"]), &rec); err != nil {
			t.Fatal(err)
		}
		rec["future_key"] = 1 // older and newer code ignore keys they do not know
		for _, n := range rec["inv"].([]any) {
			node := n.(map[string]any)
			node["zz"] = "x"
			if _, ok := node["w"]; ok {
				node["w"] = bad
			}
		}
		b, _ := json.Marshal(rec)
		w.docs["player/alice"] = string(b)
		w2 := restart(t, w)
		w2.join(1, "alice", "alice", false)
		if got := w2.probeS("state"); got != "humanoid|-|nil" {
			t.Errorf("%s: %s", name, got)
		}
		w2.line(1, "i")
		w2.expect(1, "helm")
	}
}

func TestWornDroppedListIsLogged(t *testing.T) {
	logs := captureLog(t)
	w := newWorld(t, "", wornFiles())
	w.join(1, "alice", "alice", true)
	w.probeS("setup")
	w.probeS("forge")
	quit(w)
	if !strings.Contains(logs.String(), "dropped the worn list of") {
		t.Errorf("a dropped worn list was not logged:\n%s", logs)
	}
}

func TestWornNeverWrittenForAFloor(t *testing.T) {
	w := newWorld(t, "", wornFiles())
	w.join(1, "alice", "alice", true)
	w.probeS("floor")
	w.advance(11 * time.Second)
	if f := w.floor(); !strings.Contains(f, "areas/t/helm") || strings.Contains(f, `"w"`) {
		t.Errorf("floor: %s", f)
	}
	// A saved floor node that carries w is restored without worn state.
	w.docs["world/room/"+hall] = `{"v":1,"items":[{"p":"areas/t/helm","u":"u9","w":["head1"]}]}`
	w2 := restart(t, w)
	if out := w2.join(1, "bobby", "bobby", true); !strings.Contains(out, "helm lies here.") {
		t.Errorf("floor node: %q", out)
	}
}
