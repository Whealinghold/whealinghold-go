package luart

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Small tests for what the laws (covers_law, species_law, wear_law, worn_persist_law) do not reach.

// A part that is optional and has no slot in the body is skipped when wearing, so the worn list
// has no ids for it. A later scan must still accept the list (found by WearLaw: the next scan
// cleared the claim, so the item was "worn" for one call and then not).
func TestWearOptionalPartTheBodyCannotHoldSurvivesAScan(t *testing.T) {
	got := wearRT(t, "", `local s = who("snake") local p = item("plate", s) local r = res(s:wear(p))
local n = #s:wearing() local after = worn(p) local u = res(s:unwear(p)) return r .. "|" .. n .. "|" .. after .. "|" .. u .. "|" .. worn(p)`)
	if want := "true:You wear plate.|1|torso1|true:You remove plate.|-"; got != want {
		t.Errorf("optional part on a body without arms: %q, want %q", got, want)
	}
	// An optional part that the body can hold is required, and listed.
	got = wearRT(t, "", `local a = who("human") local p = item("plate", a) a:wear(p) local n = #a:wearing() return n .. "|" .. worn(p)`)
	if got != "1|torso1,arm1" {
		t.Errorf("optional part on a body with arms: %q", got)
	}
}

// The same item, worn on a body without the optional part, survives a save and a login.
func TestWornOptionalPartSurvivesALogin(t *testing.T) {
	files := wornFiles()
	files["areas/t/mask.lua"] = `return setmetatable({ name = "mask", desc = "x", persist = true, covers = { "head", "arm?" } }, { __index = inherit("lode/std/item") })`
	files["areas/t/wp.lua"] = strings.Replace(files["areas/t/wp.lua"], `local h = clone_object("areas/t/helm") h:move(p)`,
		`local h = clone_object("areas/t/mask") h:move(p)`, 1)
	files["areas/t/wp.lua"] = strings.Replace(files["areas/t/wp.lua"], `p:set_species("humanoid")`, `p:set_species("serpentine")`, 1)
	files["areas/t/wp.lua"] = strings.Replace(files["areas/t/wp.lua"], `find(p, "helm")`, `find(p, "mask")`, 1)
	w := newWorld(t, "", files)
	w.join(1, "alice", "alice", true)
	if got := w.probeS("setup"); got != "truetrue" {
		t.Fatalf("setup: %s", got)
	}
	quit(w)
	w2 := restart(t, w)
	w2.join(1, "alice", "alice", false)
	if got := w2.probeS("state"); !strings.HasPrefix(got, "serpentine|head1|") {
		t.Errorf("after the login: %s", got)
	}
}

// The five shipped bases, with the kinds and counts the species guide lists, no tags and no flavour.
func TestShippedBasesHaveTheDocumentedKindsAndCounts(t *testing.T) {
	for name, body := range shippedBodies {
		var ids []string
		for _, s := range mkBody(body...) {
			ids = append(ids, s.id)
		}
		want := strings.Join(ids, " ") + " | "
		if got := specRT(t, nil, `show(Species.resolve("`+name+`"))`); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
		if got := specRT(t, nil, `tostring(Species.resolve("`+name+`").game)`); got != "nil" {
			t.Errorf("%s has a game table: %q", name, got)
		}
	}
	files, err := filepath.Glob("../../../../lib/lode/species/*.lua")
	if err != nil || len(files) != len(shippedBodies) {
		t.Errorf("shipped species files: %v (%v), want %d", files, err, len(shippedBodies))
	}
}

// Every way the covers field can be wrong is an error that names the file, the field and the entry.
func TestPreludeCoversEachRejection(t *testing.T) {
	cases := []struct{ name, covers, want string }{
		{"layer", `{ "head@oter" }`, "item.covers[1]: unknown layer 'oter' (did you mean 'outer'?)"},
		{"twice", `{ "head", "head@base" }`, "item.covers[2]: 'head@base' is listed twice"},
		{"all with a number", `{ "foot*all*2" }`, "item.covers[1]: bad count 'all*2'"},
		{"empty layer", `{ "head@" }`, "item.covers[1]: has an empty layer"},
		{"double question mark", `{ "head??" }`, "item.covers[1]: is not kind[@layer][*N|*all][?]"},
		{"too many", `{ "head", "head@under", "arm", "arm@under", "leg", "leg@under", "foot", "foot@under", "hand" }`, "item.covers: at most 8 entries"},
		{"empty", `{}`, "item.covers: must have at least one entry"},
		{"not a string", `{ "head", 5 }`, "item.covers[2]: expected a short string, got number"},
		{"count 17", `{ "foot*17" }`, "item.covers[1]: count must be 1 to 16"},
		{"digit kind", `{ "foot1" }`, "item.covers[1]: unknown kind 'foot1'"},
		{"upper case", `{ "Head" }`, "item.covers[1]: unknown kind 'Head'"},
		{"long entry", `{ string.rep("a", 65) }`, "item.covers[1]: expected a short string"},
	}
	files := map[string]string{}
	for _, c := range cases {
		files["bad/"+strings.ReplaceAll(c.name, " ", "_")+".lua"] = `return item { name = "x", desc = "y", covers = ` + c.covers + ` }`
	}
	rt, _, _ := realRT(t, files)
	for _, c := range cases {
		_, err := rt.load("bad/" + strings.ReplaceAll(c.name, " ", "_"))
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "bad/") {
			t.Errorf("%s: %v, want %q (and the file)", c.name, err, c.want)
		}
	}
}

// An NPC's species is checked when its file loads: each mistake is an error that names the file.
func TestNpcSpeciesMistakesNameTheFile(t *testing.T) {
	files := map[string]string{
		"game/species/brokenfile.lua": `return {`,
		"game/species/avian.lua":      `return { body = { "head" } }`,
		"game/species/looper.lua":     `return { base = "looper" }`,
	}
	cases := map[string]string{
		"empty":    `""`,
		"case":     `"Humanoid"`,
		"path":     `"../x"`,
		"field":    `{ bsae = "humanoid" }`,
		"tag":      `{ tags = { "Bad Tag" } }`,
		"tagtype":  `{ tags = "x" }`,
		"broken":   `"brokenfile"`,
		"clash":    `"avian"`,
		"loop":     `"looper"`,
		"below":    `{ base = "serpentine", remove = { "tail*2" } }`,
		"toomany":  `{ body = { "arm*16", "leg*16", "hand*16", "foot*16", "head*16" } }`,
		"basetype": `{ base = 5 }`,
	}
	want := map[string]string{
		"empty": "bad species name", "case": "bad species name", "path": "bad species name", "field": "unknown field bsae",
		"tag": "tags[1]", "tagtype": "tags: must be a list", "broken": "is broken", "clash": "in both lode/ and game/",
		"loop": "loops back", "below": "remove[1]: takes 2 tail but the body has 1", "toomany": "more than 64 parts", "basetype": "base: must be a species name",
	}
	for n, spec := range cases {
		files["t/"+n+".lua"] = `return npc { name = "x", desc = "y", species = ` + spec + ` }`
	}
	rt, _, _ := realRT(t, files)
	for n := range cases {
		if _, err := rt.load("t/" + n); err == nil || !strings.Contains(err.Error(), "t/"+n+".lua") ||
			!strings.Contains(err.Error(), "npc.species: ") || !strings.Contains(err.Error(), want[n]) {
			t.Errorf("%s: %v, want a message with the file, npc.species and %q", n, err, want[n])
		}
	}
}

// The genre guard (TestStdIsGenreNeutral) scans lode/std, lode/util, lode/species and the slot and
// tag defaults. The wearing code also lives in the verbs and the world service: scan those too, and
// check that the guard's directories hold every file of the feature.
func TestWearingCodeIsGenreNeutralEverywhere(t *testing.T) {
	banned := regexp.MustCompile(`(?i)\b(undead|elf|elves|orc|orcs|mana|sword|dragon|wizard|goblin|zombie|vampire|spell|helm|helmet|centaur|brass|knight|castle|sorcerer|dwarf|dwarves|troll|potion)\b`)
	root := "../../../../lib/lode"
	for _, f := range []string{"std/wearer.lua", "std/living.lua", "std/player.lua", "std/npc.lua", "std/item.lua", "std/prelude.lua", "std/schema.lua",
		"util/covers.lua", "util/species.lua", "util/hooks.lua", "defaults/slots.lua", "defaults/tags.lua"} {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			t.Errorf("a file of the feature moved out of the guard's directories: %v", err)
		}
	}
	for _, f := range []string{"cmds/players/wear.lua", "cmds/players/remove.lua", "cmds/players/equipment.lua", "daemons/world.lua", "master.lua"} {
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		if m := banned.Find(b); m != nil {
			t.Errorf("%s: genre word %q", f, m)
		}
	}
}
