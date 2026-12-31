package luart

import (
	"os"
	"strings"
	"testing"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// The Lode/game split: a game's files extend the shipped lib without editing it.

const splitProbe = `local P = {}
function P:start() return load_object("lode/util/config").get("world").start end
function P:preload() return #(load_object("lode/util/config").get("world").preload or {}) end
function P:shipped() local ok, e = pcall(load_object("lode/cmds/cmd").add, "look", function() end); return tostring(ok) .. ":" .. tostring(e) end
function P:newverb() local ok, e = pcall(load_object("lode/cmds/cmd").add, "wave", function() end); return tostring(ok) end
function P:slash(m) local ok = pcall(m.command, m, "/wave", function() end); local bad = pcall(m.command, m, "wave", function() end); return tostring(ok) .. ":" .. tostring(bad) end
return P`

func TestGameConfigOverlay(t *testing.T) {
	rt, _, _ := realRT(t, map[string]string{
		"game/config/world.lua": `return { start = "lode/examples/start/lane" }`,
		"t/p.lua":               splitProbe,
	})
	p := mustClone(t, rt, "t/p")
	if got, err := call(rt, p, "start"); err != nil || got != "lode/examples/start/lane" {
		t.Errorf("the game's start should win: %q %v", got, err)
	}
	// A key the game did not set keeps the shipped default.
	if got, err := call(rt, p, "preload"); err != nil || got != "0" {
		t.Errorf("preload: %q %v", got, err)
	}
}

func TestGameConfigWithoutOverrideUsesDefaults(t *testing.T) {
	rt, _, _ := realRT(t, map[string]string{"t/p.lua": splitProbe})
	if got, err := call(rt, mustClone(t, rt, "t/p"), "start"); err != nil || got != "lode/examples/start/square" {
		t.Errorf("default start: %q %v", got, err)
	}
}

// A game config that is there but broken stops the boot with its file name, so a typo is not
// mistaken for "no overrides".
func TestGameConfigBrokenFileStopsBoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "game/config/world.lua", `return {`)
	rt, err := New(Config{LibDir: dir, Master: "game/master"}, &recorder{sent: map[vm.ConnID]string{}})
	if rt != nil {
		rt.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "game/config/world.lua") {
		t.Errorf("boot should fail naming the game config: %v", err)
	}
}

func TestGameVerbsAndCommands(t *testing.T) {
	rt, _, _ := realRT(t, map[string]string{"t/p.lua": splitProbe})
	p := mustClone(t, rt, "t/p")
	if got, err := call(rt, p, "shipped"); err != nil || !strings.HasPrefix(got, "false:") || !strings.Contains(got, "shipped verb") {
		t.Errorf("a game must not replace a shipped verb: %q %v", got, err)
	}
	if got, err := call(rt, p, "newverb"); err != nil || got != "true" {
		t.Errorf("a new verb is allowed: %q %v", got, err)
	}
	if got, err := call(rt, p, "slash", rt.master); err != nil || got != "true:false" {
		t.Errorf("slash command registration (good name, bad name): %q %v", got, err)
	}
}

func TestGameNeedsNewerLode(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	for req, want := range map[string]string{"0.1": "", "0.0": "", "9.0": "needs Lode 9.0", "0.99": "needs Lode 0.99", "1.0": "needs Lode 1.0"} {
		write(t, dir, "game/master.lua", `local Base = inherit("lode/master")
local Game = setmetatable({}, { __index = Base })
Game.requires_lode = "`+req+`"
return Game`)
		rt, err := New(Config{LibDir: dir, Master: "game/master"}, &recorder{sent: map[vm.ConnID]string{}})
		if rt != nil {
			rt.Close()
		}
		switch {
		case want == "" && err != nil:
			t.Errorf("requires_lode %q should boot: %v", req, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("requires_lode %q should fail with %q: %v", req, want, err)
		}
	}
}

// "/set" is a shipped command, but "/settle" is not: a game command that starts with "/set" must
// reach the game's handler and not be taken as "/set settle".
func TestGameSlashCommandStartingWithSet(t *testing.T) {
	rt, _, _ := realRT(t, map[string]string{"t/p.lua": `local P = {}
function P:run(m)
  m.players[7] = { name = function() return "bob" end, tell = function() end }
  local hit = ""
  m:command("/settle", function(_, _, args) hit = "settle:" .. args end)
  m:input(7, "/settle now")
  return hit
end
return P`})
	if got, err := call(rt, mustClone(t, rt, "t/p"), "run", rt.master); err != nil || got != "settle:now" {
		t.Errorf("/settle should reach the game command: %q %v", got, err)
	}
}

// A game config that loads a missing file is broken, not absent: it must not fall back to the
// shipped defaults without a word.
func TestGameConfigMissingDependencyStopsBoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "game/config/world.lua", `return load_object("game/config/nowhere")`)
	rt, err := New(Config{LibDir: dir, Master: "game/master"}, &recorder{sent: map[vm.ConnID]string{}})
	if rt != nil {
		rt.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "game/config/nowhere") {
		t.Errorf("boot should fail naming the missing file: %v", err)
	}
}
