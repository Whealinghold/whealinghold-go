package luart

import (
	"os"
	"testing"
)

// Mutation proof for link dead (R102) and /pace (R101), as for the encounter clock
// (encounter_mutants_test.go): break the lib on purpose, one change at a time, and the law or the
// unit tests must fail for each. `just mutate-linkdead`. Not listed: taking the preference store
// down again at resume (Prefs.release before the id changes), which only matters when a store
// was made while the player was gone, and nothing does that yet.

var ldMutants = []encMutant{
	{"ld_keep_without_fight", "lode/master.lua",
		`return reg ~= nil and reg:of(p) ~= nil and not elsewhere(self, id, name)`, `return not elsewhere(self, id, name)`},
	{"ld_keep_without_placed", "lode/master.lua",
		`get().linkdead_seconds == 0 or not p.placed then`, `get().linkdead_seconds == 0 then`},
	{"ld_keep_on_takeover", "lode/master.lua",
		`reg:of(p) ~= nil and not elsewhere(self, id, name)`, `reg:of(p) ~= nil`},
	{"ld_setting_ignored", "lode/master.lua",
		`get().linkdead_seconds == 0 or not p.placed`, `get().linkdead_seconds == -1 or not p.placed`},
	{"ld_session_kept", "lode/master.lua",
		"  self.accounts:left(id)\n  if keeps(", "  if keeps("},
	{"ld_flag_not_set", "lode/master.lua",
		`p.linkdead, p.linkdead_since = true, time()`, `p.linkdead_since = time()`},
	{"ld_flag_not_cleared", "lode/master.lua",
		`p.id, p.role, p.linkdead, p.linkdead_since = id, role, nil, nil`, `p.id, p.role = id, role`},
	{"ld_resume_clones", "lode/master.lua",
		`if objectp(kept) then return resume(self, kept, id, role) end`, `if false then return resume(self, kept, id, role) end`},
	{"ld_resume_not_in_players", "lode/master.lua",
		"  self.players[id] = p\n  pcall(metric_count, \"linkdead\", 1, \"resumed\")", "  pcall(metric_count, \"linkdead\", 1, \"resumed\")"},
	{"ld_resume_entry_stays", "lode/master.lua",
		"  self.linkdead[p:name()] = nil\n", ""},
	{"ld_sweep_no_time", "lode/master.lua",
		`elseif time() - p.linkdead_since >= limit then`, `elseif false then`},
	{"ld_sweep_no_fight_end", "lode/master.lua",
		`elseif not (reg and reg:of(p)) then reap(self, name, p, "reaped_fight")`, `elseif false then reap(self, name, p, "reaped_fight")`},
	{"ld_sweep_not_called", "lode/master.lua",
		"  self.beats = self.beats + 1\n  sweep(self)\n", "  self.beats = self.beats + 1\n"},
	{"ld_clamp_removed", "lode/daemons/settings.lua",
		`math.max(math.floor(cfg.linkdead_seconds), 10)`, `math.floor(cfg.linkdead_seconds)`},
	{"ld_reap_no_destruct", "lode/master.lua",
		"  destruct(p)\n  pcall(metric_count, \"linkdead\", 1, how)", "  pcall(metric_count, \"linkdead\", 1, how)"},
	{"ld_reap_entry_stays", "lode/master.lua",
		"  self.linkdead[name] = nil\n  if not objectp(p) then return end", "  if not objectp(p) then return end"},
	{"ld_reap_no_save", "lode/master.lua",
		"  p:save()\n  load_object(\"lode/util/prefs\").release(p)\n  destruct(p)", "  load_object(\"lode/util/prefs\").release(p)\n  destruct(p)"},
	{"ld_tell_unguarded", "lode/std/player.lua",
		`function Player:tell(text) if not self.linkdead then send(self.id, text) end end`, `function Player:tell(text) send(self.id, text) end`},
	{"ld_show_unguarded", "lode/std/player.lua",
		`function Player:show(text) if not self.linkdead then send(self.id, Text.wrap_for(self.id, text)) end end`,
		`function Player:show(text) send(self.id, Text.wrap_for(self.id, text)) end`},
	{"ld_shutdown_skips", "lode/master.lua",
		`{ self.players, self.linkdead or {} }`, `{ self.players }`},
	{"pace_range_unchecked", "lode/cmds/players/pace.lua",
		`if set and not load_object("lode/std/encounter").set_pace(who, set) then return who:show(USAGE) end`,
		`if set then load_object("lode/std/encounter").set_pace(who, set) end`},
	{"pace_always_plural", "lode/cmds/players/pace.lua",
		`(n == 1 and " second" or " seconds")`, `" seconds"`},
	{"pace_next_round_unsaid", "lode/cmds/players/pace.lua",
		`    if fight then out = out .. "It takes effect`, `    if false then out = out .. "It takes effect`},
	{"pace_fraction_read", "lode/cmds/players/pace.lua",
		`if not w:match("^%d+$") then`, `if not w:match("^[%d.]+$") then`},
}

// TestLinkdeadMutants runs the law and the unit tests once for each mutant.
func TestLinkdeadMutants(t *testing.T) {
	if os.Getenv("LINKDEAD_MUTATE") == "" {
		t.Skip("set LINKDEAD_MUTATE=1 (just mutate-linkdead) to run the mutants")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sem := make(chan struct{}, 3)
	for _, m := range ldMutants {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			sem <- struct{}{}
			defer func() { <-sem }()
			runMutant(t, exe, "^(TestLinkdead[A-Z][A-Za-z]*|TestPaceCommand)$", m.name)
		})
	}
}
