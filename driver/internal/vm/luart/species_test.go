package luart

import (
	"bytes"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Game species fixtures. The centaur is fantasy, the cyborg is not: both go through the same
// code path (doc/lib/species.md, "Genre neutrality").
var speciesFiles = map[string]string{
	"game/config/slots.lua":    `return { kinds = {"head", "neck", "torso", "arm", "hand", "leg", "foot", "wing", "tail", "implant"}, layers = {"skin", "suit", "armour"}, default_layer = "suit" }`,
	"game/species/centaur.lua": `return species { base = "humanoid", remove = { "leg*2", "foot*2", "arm*2" }, add = { "leg*4", "foot*4" }, tags = { "quadruped" }, game = { size = "large" } }`,
	"game/species/cyborg.lua":  `return species { base = "humanoid", add = { "implant*2" }, tags = { "synthetic" }, game = { power = 3 } }`,
	"game/species/loop_a.lua":  `return { base = "loop_b" }`,
	"game/species/loop_b.lua":  `return { base = "loop_a" }`,
	"game/species/deep1.lua":   `return { base = "deep2" }`,
	"game/species/deep2.lua":   `return { base = "deep3" }`,
	"game/species/deep3.lua":   `return { base = "deep4" }`,
	"game/species/deep4.lua":   `return { base = "deep5" }`,
	"game/species/deep5.lua":   `return { base = "hum" }`,
	"game/species/hum.lua":     `return { body = { "head" } }`,
	"game/species/broken.lua":  `return {`,
	"game/species/typo.lua":    `return { bsae = "humanoid" }`,
	"game/species/ghost.lua":   `return { base = "nothing_here" }`,
	"game/species/big.lua":     `return { body = { "arm*16", "leg*16", "hand*16", "foot*16" }, add = { "head*16" } }`,
	"game/species/taggy.lua":   `return { tags = { "a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q" } }`,
	"game/species/other.lua":   `return { base = "humanoid", add = { "implant" } }`,
	"game/species/plain.lua":   `return { base = "humanoid", add = { "implant*2" }, tags = { "synthetic" }, game = { power = 3 } }`,
	"game/species/fn.lua":      `return { game = { f = function() end } }`,
	"game/species/oid.lua":     `return species { base = "quadruped", body = { "arm" }, add = { "wing" } }`,
	"game/species/neg.lua":     `return { base = "quadruped", remove = { "head*2" } }`,
	"game/species/ctor.lua":    `return species { bse = "x" }`,
}

func specRT(t *testing.T, extra map[string]string, expr string) string {
	t.Helper()
	files := map[string]string{"t/probe.lua": `local Species = load_object("lode/util/species")
local function show(r, err)
  if not r then return "ERR " .. err end
  local ids, tags = {}, {}
  for i, s in ipairs(r.body) do ids[i] = s.id end
  for k in pairs(r.tags) do tags[#tags + 1] = k end
  table.sort(tags)
  return table.concat(ids, " ") .. " | " .. table.concat(tags, ",")
end
local P = {}
function P:run() return ` + expr + ` end
return P`}
	for k, v := range speciesFiles {
		files[k] = v
	}
	for k, v := range extra {
		files[k] = v
	}
	rt, _, _ := realRT(t, files)
	got, err := call_(rt, t)
	if err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	return got
}

func TestSpeciesResolve(t *testing.T) {
	human := "head1 torso1 arm1 arm2 hand1 hand2 leg1 leg2 foot1 foot2 "
	cases := []struct{ name, expr, want string }{
		{"shipped base", `show(Species.resolve("humanoid"))`, human + "| "},
		{"quadruped", `show(Species.resolve("quadruped"))`, "head1 neck1 torso1 leg1 leg2 leg3 leg4 foot1 foot2 foot3 foot4 tail1 | "},
		{"inline add and remove", `show(Species.resolve({ base = "humanoid", add = { "wing*2", "tail" }, remove = { "arm*2" } }))`,
			"head1 torso1 hand1 hand2 leg1 leg2 foot1 foot2 wing1 wing2 tail1 | "},
		{"body without a base", `show(Species.resolve({ body = { "head", "tail*2" }, tags = { "x" } }))`, "head1 tail1 tail2 | x"},
		{"body replaces the base body", `show(Species.resolve({ base = "humanoid", body = { "head" }, remove_tags = { "nope" } }))`, "head1 | "},
		{"empty species", `show(Species.resolve({}))`, " | "},
		{"tags and remove_tags", `show(Species.resolve({ base = "cyborg", tags = { "extra" }, remove_tags = { "synthetic" } }))`, human + "implant1 implant2 | extra"},
		{"game base from a lode species", `show(Species.resolve("other"))`, human + "implant1 | "},
		{"inline equals named", `tostring(show(Species.resolve("plain")) == show(Species.resolve({ base = "humanoid", add = { "implant*2" }, tags = { "synthetic" } })))`, "true"},
		{"count by kind, base order first", `show(Species.resolve("oid"))`, "arm1 wing1 | "},
		{"centaur", `show(Species.resolve("centaur"))`, "head1 torso1 hand1 hand2 leg1 leg2 leg3 leg4 foot1 foot2 foot3 foot4 | quadruped"},
		{"cyborg", `show(Species.resolve("cyborg"))`, human + "implant1 implant2 | synthetic"},
		{"game table is carried", `Species.resolve("centaur").game.size .. Species.resolve("cyborg").game.power`, "large3"},
		{"base chain of 4", `show(Species.resolve("deep5"))`, "head1 | "},
	}
	for _, c := range cases {
		if got := specRT(t, nil, c.expr); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSpeciesErrors(t *testing.T) {
	cases := []struct{ name, expr, want string }{
		{"unknown with hint", `show(Species.resolve("humanod"))`, "ERR unknown species 'humanod' (did you mean 'humanoid'?)"},
		{"bad name", `show(Species.resolve("../x"))`, "ERR bad species name"},
		{"cycle", `show(Species.resolve("loop_a"))`, "loops back"},
		{"too deep", `show(Species.resolve("deep1"))`, "deeper than 4"},
		{"unknown base", `show(Species.resolve("ghost"))`, "ERR species 'ghost': unknown species 'nothing_here'"},
		{"below zero", `show(Species.resolve("neg"))`, "remove[1]: takes 2 head but the body has 1"},
		{"unknown kind with hint", `show(Species.resolve({ add = { "hanf" } }))`, "ERR add[1]: unknown kind 'hanf' (did you mean 'hand'?)"},
		{"unknown field", `show(Species.resolve("typo"))`, "unknown field bsae (did you mean 'base'?)"},
		{"over the slot cap", `show(Species.resolve("big"))`, "more than 64 parts"},
		{"too many tags", `show(Species.resolve("taggy"))`, "tags: at most 16"},
		{"bad tag", `show(Species.resolve({ tags = { "Bad Tag" } }))`, "tags[1]: is not a tag"},
		{"long tag", `show(Species.resolve({ tags = { string.rep("a", 25) } }))`, "tags[1]: is not a tag"},
		{"function in game", `show(Species.resolve("fn"))`, "game: holds a function"},
		{"deep game", `show(Species.resolve({ game = { a = { b = { c = { d = { e = 1 } } } } } }))`, "game: is nested deeper"},
		{"object in game", `show(Species.resolve({ game = { o = clone_object("t/probe") } }))`, "game: holds an object"},
		{"not a table", `show(Species.resolve(5))`, "expected a species name or a table"},
		{"broken file", `show(Species.resolve("broken"))`, "species 'broken' is broken"},
		{"base must be a name", `show(Species.resolve({ base = {} }))`, "base: must be a species name"},
		{"never raises", `show(Species.resolve(setmetatable({}, { __index = function() error("x") end })))`, ""},
	}
	for _, c := range cases {
		got := specRT(t, nil, c.expr)
		if c.want == "" {
			continue // only the absence of a raised error matters
		}
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want it to contain %q", c.name, got, c.want)
		}
	}
}

func TestSpeciesTagListOnlyWhenConfigured(t *testing.T) {
	if got := specRT(t, nil, `show(Species.resolve({ tags = { "anything" } }))`); got != " | anything" {
		t.Errorf("no list: %q", got)
	}
	cfg := map[string]string{"game/config/tags.lua": `return { list = { "synthetic", "quadruped" } }`}
	if got := specRT(t, cfg, `show(Species.resolve({ tags = { "syntetic" } }))`); !strings.Contains(got, "tags[1]: unknown tag 'syntetic' (did you mean 'synthetic'?)") {
		t.Errorf("typo: %q", got)
	}
	if got := specRT(t, cfg, `show(Species.resolve("cyborg"))`); !strings.HasSuffix(got, "| synthetic") {
		t.Errorf("listed tag: %q", got)
	}
}

func TestSpeciesNameClashLodeAndGame(t *testing.T) {
	got := specRT(t, map[string]string{"game/species/avian.lua": `return { body = { "head" } }`}, `show(Species.resolve("avian"))`)
	if !strings.Contains(got, "in both lode/ and game/") {
		t.Errorf("clash: %q", got)
	}
}

func TestSpeciesConstructorChecksShape(t *testing.T) {
	rt, _, _ := realRT(t, map[string]string{
		"game/species/ctor.lua": speciesFiles["game/species/ctor.lua"],
		"t/probe.lua":           `local P = {} function P:run() return load_object("game/species/ctor") end return P`,
	})
	_, err := call_(rt, t)
	if err == nil || !strings.Contains(err.Error(), "game/species/ctor.lua: species: unknown field bse") {
		t.Errorf("constructor: %v", err)
	}
}

var livingFiles = map[string]string{
	"t/centaur.lua": `return npc { name = "centaur", desc = "A centaur.", species = "centaur" }`,
	"t/cyborg.lua":  `return npc { name = "cyborg", desc = "A cyborg.", species = "cyborg" }`,
	"t/inline.lua":  `return npc { name = "imp", desc = "An imp.", species = { base = "humanoid", add = { "wing*2" }, tags = { "flier" } } }`,
	"t/plain.lua":   `return npc { name = "rock", desc = "A rock." }`,
}

func livingRT(t *testing.T, extra map[string]string, expr string) string {
	t.Helper()
	files := map[string]string{}
	for k, v := range livingFiles {
		files[k] = v
	}
	for k, v := range extra {
		files[k] = v
	}
	return specRT(t, files, expr)
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

func TestLivingSpecies(t *testing.T) {
	ids := `(function(o) local t = {} for i, s in ipairs(o:body()) do t[i] = s.id end return table.concat(t, " ") end)`
	cases := []struct{ name, expr, want string }{
		{"default is empty", `#clone_object("t/plain"):body() .. tostring(clone_object("t/plain"):has_tag("x")) .. tostring(clone_object("t/plain"):species_name())`, "0falsenil"},
		{"centaur", ids + `(clone_object("t/centaur"))`, "head1 torso1 hand1 hand2 leg1 leg2 leg3 leg4 foot1 foot2 foot3 foot4"},
		{"centaur tags", `clone_object("t/centaur"):species_name() .. tostring(clone_object("t/centaur"):has_tag("quadruped")) .. clone_object("t/centaur"):species_game().size`, "centaurtruelarge"},
		{"cyborg", ids + `(clone_object("t/cyborg")) .. tostring(clone_object("t/cyborg"):has_tag("synthetic"))`, "head1 torso1 arm1 arm2 hand1 hand2 leg1 leg2 foot1 foot2 implant1 implant2true"},
		{"game table is not shared", `(function() local a, b = clone_object("t/centaur"), clone_object("t/centaur") a:species_game().size = "tiny" return a:species_game().size .. b:species_game().size end)()`, "tinylarge"},
		{"inline", `tostring(clone_object("t/inline"):species_name()) .. table.concat(clone_object("t/inline"):tags(), ",") .. #clone_object("t/inline"):body()`, "nilflier12"},
		{"set_species later", `(function() local o = clone_object("t/plain") o:set_species("avian") return #o:body() end)()`, "10"},
		{"set_species nil clears", `(function() local o = clone_object("t/centaur") o:set_species(nil) return #o:body() end)()`, "0"},
	}
	for _, c := range cases {
		if got := livingRT(t, nil, c.expr); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestLivingDefaultSpeciesFromConfig(t *testing.T) {
	got := livingRT(t, map[string]string{"game/config/slots.lua": `return { default_species = "serpentine" }`}, `#clone_object("t/plain"):body()`)
	if got != "4" {
		t.Errorf("default species: %q", got)
	}
}

func TestLivingBrokenSpeciesIsEmptyAndLogged(t *testing.T) {
	buf := captureLog(t)
	got := livingRT(t, nil, `(function() local o = clone_object("t/plain") local a = o:set_species("broken") local b = o:set_species("nope") return #o:body() .. tostring(a) .. tostring(b) .. tostring(o:set_species({ add = { "zzz" } })) end)()`)
	if got != "0falsefalsefalse" {
		t.Errorf("broken species: %q", got)
	}
	if n := strings.Count(buf.String(), "species of"); n != 3 {
		t.Errorf("want one log line per failure (3), got %d:\n%s", n, buf)
	}
	if strings.Contains(buf.String(), "\n\n") || !strings.Contains(buf.String(), "is broken") {
		t.Errorf("log: %s", buf)
	}
}

func TestNpcBuilderSpeciesErrors(t *testing.T) {
	files := map[string]string{
		"t/typo.lua":   `return npc { name = "x", desc = "y", species = "humanod" }`,
		"t/badadd.lua": `return npc { name = "x", desc = "y", species = { add = { "hanf" } } }`,
		"t/notstr.lua": `return npc { name = "x", desc = "y", species = 5 }`,
	}
	for n, want := range map[string]string{
		"typo":   "t/typo.lua: npc.species: unknown species 'humanod' (did you mean 'humanoid'?)",
		"badadd": "npc.species: add[1]: unknown kind 'hanf' (did you mean 'hand'?)",
		"notstr": "npc.species: expected a species name or a table, got number",
	} {
		rt, _, _ := realRT(t, files)
		if _, err := rt.load("t/" + n); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", n, err, want)
		}
	}
}

// The genre guard: std, util, the shipped calendars and the shipped vocabularies carry no genre word. Game files and
// example packs are exempt (doc/lib/species.md).
func TestStdIsGenreNeutral(t *testing.T) {
	banned := regexp.MustCompile(`(?i)\b(undead|elf|elves|orc|orcs|mana|sword|dragon|wizard|goblin|zombie|vampire|spell|helm|helmet|centaur|brass|knight|castle|sorcerer|dwarf|dwarves|troll|potion)\b`)
	root := "../../../../lib/lode"
	var files []string
	for _, d := range []string{"std", "util", "species", "calendars"} {
		err := filepath.WalkDir(filepath.Join(root, d), func(p string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() && strings.HasSuffix(p, ".lua") {
				files = append(files, p)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	files = append(files, filepath.Join(root, "defaults/slots.lua"), filepath.Join(root, "defaults/tags.lua"), filepath.Join(root, "defaults/calendar.lua"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := banned.Find(b); m != nil {
			t.Errorf("%s: genre word %q", f, m)
		}
	}
	if len(files) < 15 {
		t.Errorf("scanned only %d files", len(files))
	}
}
