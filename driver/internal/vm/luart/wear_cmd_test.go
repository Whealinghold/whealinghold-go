package luart

import (
	"strings"
	"testing"
)

// Phase 6: the covers field and the wear, remove and equipment verbs, through a real login.
func wearWorld(t *testing.T) *world {
	files := map[string]string{
		"lode/defaults/world.lua": `return { start = "areas/t/hall" }`,
		"areas/t/hall.lua":        `return room { name = "Hall", desc = "A bare hall." }`,
		"areas/t/helm.lua":        `return item { name = "iron helm", desc = "A helm.", ids = { "helm" }, covers = { "head" }, game = { ac = 2 } }`,
		"areas/t/mail.lua":        `return item { name = "mail shirt", desc = "Mail.", ids = { "mail" }, covers = { "torso" } }`,
		"areas/t/cloak.lua":       `return item { name = "grey cloak", desc = "A cloak.", ids = { "cloak" }, covers = { "torso@outer" } }`,
		"areas/t/rock.lua":        `return item { name = "rock", desc = "A rock.", ids = { "rock" } }`,
		"areas/t/probe.lua": `local P = {}
function P:setup()
  for _, o in ipairs(all_inventory(get_object("areas/t/hall"))) do
    if o.is_player then
      o:set_species("humanoid")
      for _, n in ipairs({ "helm", "mail", "cloak", "rock" }) do clone_object("areas/t/" .. n):move(o) end
    end
  end
end
return P`,
	}
	return newWorld(t, "", files)
}

func TestWearVerbsEndToEnd(t *testing.T) {
	w := wearWorld(t)
	w.join(1, "alice", "alice", true)
	if _, err := w.probe("setup"); err != nil {
		t.Fatal(err)
	}
	w.line(1, "equipment")
	w.expect(1, "You are wearing nothing.")
	w.line(1, "wear")
	w.expect(1, "Wear what?")
	w.line(1, "wear sword")
	w.expect(1, "You are not carrying sword.")
	w.line(1, "wear rock")
	w.expect(1, "You can't wear rock.")
	w.line(1, "wear helm")
	w.expect(1, "You wear iron helm.")
	w.line(1, "wear helm")
	w.expect(1, "You are already wearing iron helm.")
	w.line(1, "wear mail")
	w.expect(1, "You wear mail shirt.")
	w.line(1, "wear cloak")
	w.expect(1, "You wear grey cloak.")
	w.line(1, "remove mail")
	w.expect(1, "take off grey cloak first")
	w.line(1, "drop helm")
	w.expect(1, "Take it off first.")
	w.line(1, "equipment")
	w.expect(1, "iron helm on head (base layer)")
	w.line(1, "equipment please")
	if got := w.take(1); !strings.Contains(got, "alice: equipment please") || strings.Contains(got, "You are wearing") {
		t.Errorf("equipment with a word after it must be chat, got %q", got)
	}
	w.line(1, "remove cloak")
	w.expect(1, "You remove grey cloak.")
	w.line(1, "remove mail")
	w.expect(1, "You remove mail shirt.")
	w.line(1, "remove mail")
	w.expect(1, "You are not wearing mail shirt.")
}

func TestPreludeCoversErrors(t *testing.T) {
	cases := map[string]struct{ src, want string }{
		"kind":   {`return item { name = "x", desc = "y", covers = { "head", "hnad" } }`, "item.covers[2]: unknown kind 'hnad' (did you mean 'head'?)"},
		"count":  {`return item { name = "x", desc = "y", covers = { "foot*0" } }`, "item.covers[1]: count must be 1 to 16"},
		"opt":    {`return item { name = "x", desc = "y", covers = { "arm?" } }`, "item.covers: needs at least one part without '?'"},
		"type":   {`return item { name = "x", desc = "y", covers = "head" }`, "item.covers: expected a list of strings, got string"},
		"game":   {`return item { name = "x", desc = "y", game = { f = function() end } }`, "item.game: holds a function"},
		"gameok": {`return item { name = "x", desc = "y", covers = { "head" }, game = { ac = 2 } }`, ""},
	}
	files := map[string]string{}
	for n, c := range cases {
		files["bad/"+n+".lua"] = c.src
	}
	w := newWorld(t, "", files)
	for n, c := range cases {
		err := w.rt.guard(func() error { _, err := w.rt.load("bad/" + n); return err })
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: %v", n, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v\nwant %q", n, err, c.want)
		}
	}
}
