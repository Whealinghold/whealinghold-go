package luart

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

// Mutation proof for EncounterLaw. A law that merely passes proves little: this breaks the lib on
// purpose, one small change at a time, and the law must fail for each. Run it with
// `just mutate-encounter` (several minutes: one law run per mutant). It is off in the normal test
// run. Each mutant is applied to the temporary copy of lib/ that the law boots from, never to the
// files in the repository.
//
// Mutants that do not change what the lib does are not listed. They were checked by reading the
// code: pace p >= 0 (a pace of 0 raises nothing: max(top, 0) is top), refloor without its
// running check (refloor is only called while the fight runs), refloor placed before the quiet count (refloor reads only paces and
// the floor, the count reads only melee, and no hook of the law sees both), and the daemon's claim
// with `e ~= enc` replaced by true (add answers "already here" before it asks the daemon, so claim
// never sees the encounter that already holds the fighter). The check after on_absent is left out
// too: a gone fighter always has no choice, so default_action runs next and its check does the same.

type encMutant struct{ name, file, old, new string }

var encMutants = []encMutant{
	{"try_returns_error_text", "lode/std/encounter.lua",
		"  self:finish(\"error\")\n  return nil\nend",
		"  self:finish(\"error\")\n  return tostring(res)\nend"},
	{"on_pace_always_plural", "lode/std/encounter.lua",
		`local unit = floor == 1 and " second" or " seconds"`,
		`local unit = " seconds"`},
	{"add_ended_unchecked", "lode/std/encounter.lua",
		`if not self:has(f) then return false, "ended" end`,
		``},
	{"start_quiet_kept", "lode/std/encounter.lua",
		`self.round, self.quiet, self.floor = 0, 0, 0`,
		`self.round, self.floor = 0, 0`},
	{"absent_rounds_junk_unchecked", "lode/std/encounter.lua",
		`type(most) == "number" and`,
		`most ~= nil and`},
	{"missed_dead_kept", "lode/std/encounter.lua",
		`self.missed[f] = nil
      count("encounter_presence", "destroyed")`,
		`count("encounter_presence", "destroyed")`},
	{"pace_npc_allowed", "lode/std/encounter.lua",
		`if not (objectp(f) and f.is_player) then return nil end`,
		`if not objectp(f) then return nil end`},
	{"master_makers_encounters_open", "lode/master.lua",
		`["lode/daemons/encounters"] = "lode/master.lua",`,
		``},
	{"claim_skipped", "lode/std/encounter.lua",
		`local ok, other = reg:claim(f, self)`,
		`local ok, other = true, nil`},
	{"refused_still_added", "lode/std/encounter.lua",
		`return false, "busy"`,
		`-- x`},
	{"remove_no_release", "lode/std/encounter.lua",
		`if reg then reg:release(f, self) end
end

-- The player's`,
		`end

-- The player's`},
	{"finish_no_release", "lode/std/encounter.lua",
		`if reg then reg:release(f, self) end
  end`,
		`end`},
	{"finish_no_clear", "lode/std/encounter.lua",
		`self.fighters, self.pending, self.fresh, self.missed = {}, {}, {}, {} -- an ended`,
		`self.missed = {} -- an ended`},
	{"finish_gen_not_bumped", "lode/std/encounter.lua",
		`self.gen = self.gen + 1`,
		`self.gen = self.gen`},
	{"finish_timer_kept", "lode/std/encounter.lua",
		`if self.timer then remove_call_out(self.timer) end
  -- Not through try`,
		`-- Not through try`},
	{"finish_on_end_unprotected", "lode/std/encounter.lua",
		`local ok, err = pcall(self.on_end, self, reason)`,
		`local ok, err = true, self:on_end(reason)`},
	{"finish_no_restart_guard", "lode/std/encounter.lua",
		`if self.running then return end -- on_end`,
		`-- on_end`},
	{"start_floor_kept", "lode/std/encounter.lua",
		`self.round, self.quiet, self.floor = 0, 0, 0`,
		`self.round, self.quiet = 0, 0`},
	{"start_round_kept", "lode/std/encounter.lua",
		`self.round, self.quiet, self.floor = 0, 0, 0`,
		`self.quiet, self.floor = 0, 0`},
	{"start_pending_kept", "lode/std/encounter.lua",
		`self.pending, self.fresh, self.missed = {}, {}, {}
  local gen`,
		`local gen`},
	{"add_fresh_always", "lode/std/encounter.lua",
		`if self.running and not self.resolving then`,
		`if self.running then`},
	{"add_fresh_never", "lode/std/encounter.lua",
		`if self.running and not self.resolving then self.fresh[f] = true end`,
		``},
	{"add_not_appended", "lode/std/encounter.lua",
		`  self.fighters[#self.fighters + 1] = f
  -- acts`,
		`  -- acts`},
	{"refused_hook_unprotected", "lode/std/encounter.lua",
		`local hooked, err = pcall(self.on_refused, self, f, other)`,
		`local hooked, err = true, self:on_refused(f, other)`},
	{"quiet_inverted", "lode/std/encounter.lua",
		`self.quiet = melee and 0 or self.quiet + 1`,
		`self.quiet = melee and self.quiet + 1 or 0`},
	{"slow_to_fast_always", "lode/std/encounter.lua",
		`if from == "slow" and melee then`,
		`if from == "slow" then`},
	{"mode_ignored", "lode/std/encounter.lua",
		`if self.mode == "two-speed" then`,
		`if true then`},
	{"cap_not_applied", "lode/std/encounter.lua",
		`math.max(top, math.min(p, cap))`,
		`math.max(top, p)`},
	{"pace_sum", "lode/std/encounter.lua",
		`top = math.max(top, math.min(p, cap))`,
		`top = top + math.min(p, cap)`},
	{"round_len_min", "lode/std/encounter.lua",
		`math.max(self:length(speed), self.floor)`,
		`math.min(self:length(speed), self.floor)`},
	{"length_swapped", "lode/std/encounter.lua",
		`speed == "fast" and 2 or 6`,
		`speed == "fast" and 6 or 2`},
	{"refloor_inverted", "lode/std/encounter.lua",
		`if floor ~= self.floor then`,
		`if floor == self.floor then`},
	{"on_pace_format_int", "lode/std/encounter.lua",
		`string.format("%g", floor)`,
		`string.format("%d", floor)`},
	{"pending_not_cleared", "lode/std/encounter.lua",
		`self.pending, self.fresh = {}, {}
  self.round = self.round + 1`,
		`self.fresh = {}
  self.round = self.round + 1`},
	{"fresh_not_cleared", "lode/std/encounter.lua",
		`self.pending, self.fresh = {}, {}
  self.round = self.round + 1`,
		`self.pending = {}
  self.round = self.round + 1`},
	{"round_not_incremented", "lode/std/encounter.lua",
		`self.round = self.round + 1`,
		`self.round = self.round`},
	{"empty_finish_gone", "lode/std/encounter.lua",
		`if n == 0 then return self:finish("empty") end`,
		``},
	{"empty_n_le1", "lode/std/encounter.lua",
		`if n == 0 then`,
		`if n <= 1 then`},
	{"choose_no_member", "lode/std/encounter.lua",
		`if not self:has(f) then return false end
  self.pending`,
		`self.pending`},
	{"remove_pending_kept", "lode/std/encounter.lua",
		`self.pending[f], self.fresh[f], self.missed[f] = nil, nil, nil`,
		`self.fresh[f], self.missed[f] = nil, nil`},
	{"resolving_not_reset", "lode/std/encounter.lua",
		`self:play()
  self.resolving = false`,
		`self:play()`},
	{"on_round_gen_unchecked", "lode/std/encounter.lua",
		`try(self, "on_round", self.round)
  if self.gen ~= gen then return end`,
		`try(self, "on_round", self.round)`},
	{"on_speed_changed_true", "lode/std/encounter.lua",
		`try(self, "on_speed", to, changed or false)`,
		`try(self, "on_speed", to, true)`},
	{"start_when_running", "lode/std/encounter.lua",
		`if self.running then return false end`,
		`if false then return false end`},
	{"start_double_schedule", "lode/std/encounter.lua",
		`if self.running and self.gen == gen then self:schedule() end`,
		`self:schedule()`},
	{"try_no_finish", "lode/std/encounter.lua",
		`self:finish("error")`,
		``},
	{"has_inverted", "lode/std/encounter.lua",
		`if g == f then return true end`,
		`if g ~= f then return true end`},
	{"add_dup_allowed", "lode/std/encounter.lua",
		`if self:has(f) then return false, "already here" end`,
		``},
	{"add_notobj_allowed", "lode/std/encounter.lua",
		`if not objectp(f) then return false, "not a fighter" end`,
		``},
	{"play_live_filter_gone", "lode/std/encounter.lua",
		`if objectp(f) then
      live[#live + 1] = f
    else -- destructed mid-fight: no hook and no log say so, the count does
      self.missed[f] = nil
      count("encounter_presence", "destroyed")
    end`,
		`live[#live + 1] = f`},
	{"d_release_any", "lode/daemons/encounters.lua",
		`if self.map[f] == enc then`,
		`if true then`},
	{"d_of_no_enc_live", "lode/daemons/encounters.lua",
		`e ~= nil and objectp(f) and objectp(e)`,
		`e ~= nil and objectp(f)`},
	{"d_of_no_f_live", "lode/daemons/encounters.lua",
		`e ~= nil and objectp(f) and objectp(e)`,
		`e ~= nil and objectp(e)`},
	{"d_claim_other_ok", "lode/daemons/encounters.lua",
		`if e ~= nil and e ~= enc then return false, e end`,
		`if false then return false, e end`},
	{"d_claim_no_sweep", "lode/daemons/encounters.lua",
		`if not live(self, k) then self.map[k] = nil end`,
		`if false then self.map[k] = nil end`},
	{"d_claim_no_store", "lode/daemons/encounters.lua",
		`self.map[f] = enc
  return true`,
		`return true`},
	{"d_claim_no_other", "lode/daemons/encounters.lua",
		`return false, e end`,
		`return false end`},
	{"calm_off_by_one", "lode/std/encounter.lua",
		`self.quiet >= calm`,
		`self.quiet > calm`},
	{"calm_hardcoded", "lode/std/encounter.lua",
		`self.quiet >= calm`,
		`self.quiet >= 3`},
	{"calm_unprotected", "lode/std/encounter.lua",
		`local calm = try(self, "calm_rounds")`,
		`local calm = self:calm_rounds()`},
	{"calm_gen_unchecked", "lode/std/encounter.lua",
		`local calm = try(self, "calm_rounds") -- a failing hook ends the fight, not the timer chain
      if self.gen ~= gen then return end`,
		`local calm = try(self, "calm_rounds")`},
	{"calm_type_unchecked", "lode/std/encounter.lua",
		`type(calm) == "number" and self.quiet`,
		`self.quiet`},
	{"default_ignores_pending", "lode/std/encounter.lua",
		`local action, gone = self.pending[f], here == false`,
		`local action, gone = nil, here == false`},
	{"default_unprotected", "lode/std/encounter.lua",
		`action = try(self, "default_action", f)`,
		`action = self:default_action(f)`},
	{"default_gen_unchecked", "lode/std/encounter.lua",
		`action = try(self, "default_action", f) -- a game's default may raise too (S17)
        if self.gen ~= gen then return end`,
		`action = try(self, "default_action", f)`},
	{"arm_unprotected", "lode/std/encounter.lua",
		`function Enc:schedule() try(self, "arm") end`,
		`function Enc:schedule() self:arm() end`},
	{"differs_unprotected", "lode/std/encounter.lua",
		`local changed = try(self, "differs", from, to)`,
		`local changed = self:differs(from, to)`},
	{"differs_gen_unchecked", "lode/std/encounter.lua",
		`local changed = try(self, "differs", from, to)
      if self.gen ~= gen then return end`,
		`local changed = try(self, "differs", from, to)`},
	{"differs_nil_is_true", "lode/std/encounter.lua",
		`changed or false`,
		`changed ~= false`},
	{"on_speed_gen_unchecked", "lode/std/encounter.lua",
		`try(self, "on_speed", to, changed or false)
      if self.gen ~= gen then return end`,
		`try(self, "on_speed", to, changed or false)`},
	{"pace_floor_unprotected", "lode/std/encounter.lua",
		`local floor = try(self, "pace_floor")`,
		`local floor = self:pace_floor()`},
	{"refloor_nil_unchecked", "lode/std/encounter.lua",
		`if not self.running or floor == nil then return end`,
		`if not self.running then return end`},
	{"refloor_gen_unchecked", "lode/std/encounter.lua",
		`self:refloor()
  if self.gen ~= gen then return end`,
		`self:refloor()`},
	{"in_melee_gen_unchecked", "lode/std/encounter.lua",
		`try(self, "in_melee", f) then melee = true end
    if self.gen ~= gen then return end`,
		`try(self, "in_melee", f) then melee = true end`},
	{"on_pace_unprotected", "lode/std/encounter.lua",
		`try(self, "on_pace", floor)`,
		`self:on_pace(floor)`},
	{"on_join_unprotected", "lode/std/encounter.lua",
		`try(self, "on_join", f)`,
		`self:on_join(f)`},
	{"act_unprotected", "lode/std/encounter.lua",
		`try(self, "act", f, action)`,
		`self:act(f, action)`},
	{"act_gen_unchecked", "lode/std/encounter.lua",
		`try(self, "act", f, action)
      if self.gen ~= gen then return end`,
		`try(self, "act", f, action)`},
	{"start_refloor_gen_unchecked", "lode/std/encounter.lua",
		`if self.running and self.gen == gen then self:schedule() end`,
		`if self.running then self:schedule() end`},
	{"remove_fresh_kept", "lode/std/encounter.lua",
		`self.pending[f], self.fresh[f], self.missed[f] = nil, nil, nil`,
		`self.pending[f], self.missed[f] = nil, nil`},
	{"act_loop_objectp_gone", "lode/std/encounter.lua",
		`if not self.fresh[f] and objectp(f) and self:has(f) then`,
		`if not self.fresh[f] and self:has(f) then`},
	{"melee_loop_objectp_gone", "lode/std/encounter.lua",
		`if objectp(f) and try(self, "in_melee", f) then melee = true end`,
		`if try(self, "in_melee", f) then melee = true end`},
	{"live_count_gone", "lode/std/encounter.lua",
		`if objectp(f) then n = n + 1 end`,
		`n = n + 1`},
	{"tell_all_objectp_gone", "lode/std/encounter.lua",
		`if objectp(f) and f.tell then f:tell(text) end`,
		`if f.tell then f:tell(text) end`},
	{"pace_floor_objectp_gone", "lode/std/encounter.lua",
		`if objectp(f) and self:present(f) ~= false then
      local ok, p`,
		`if self:present(f) ~= false then
      local ok, p`},
	{"unknown_mode_two_speed", "lode/std/encounter.lua",
		`if self.mode == "two-speed" then -- takes effect`,
		`if self.mode ~= "slow" and self.mode ~= "fast" then -- takes effect`},
	{"unknown_mode_starts_fast", "lode/std/encounter.lua",
		`self.speed = self.mode == "fast" and "fast" or "slow"`,
		`self.speed = self.mode ~= "slow" and self.mode ~= "two-speed" and "fast" or "slow"`},
	{"default_asked_when_chosen", "lode/std/encounter.lua",
		`      if action == nil then -- a gone fighter always gets here, so this check also covers on_absent
        action = try(self, "default_action", f) -- a game's default may raise too (S17)
        if self.gen ~= gen then return end
        if not (objectp(f) and self:has(f)) then break end -- a hook removed or destroyed the actor (R82)
      end`,
		`      local d = try(self, "default_action", f)
      if self.gen ~= gen then return end
      if not (objectp(f) and self:has(f)) then break end -- a hook removed or destroyed the actor (R82)
      if action == nil then action = d end`},
	{"refloor_before_melee", "lode/std/encounter.lua",
		`  local melee = false
  for _, f in ipairs(copy(self.fighters)) do`,
		`  self:refloor()
  if self.gen ~= gen then return end
  local melee = false
  for _, f in ipairs(copy(self.fighters)) do`},
	{"on_round_after_melee", "lode/std/encounter.lua",
		`  try(self, "on_round", self.round)
  if self.gen ~= gen then return end
  local melee = false
  for _, f in ipairs(copy(self.fighters)) do
    if objectp(f) and try(self, "in_melee", f) then melee = true end
    if self.gen ~= gen then return end
  end`,
		`  local melee = false
  for _, f in ipairs(copy(self.fighters)) do
    if objectp(f) and try(self, "in_melee", f) then melee = true end
    if self.gen ~= gen then return end
  end
  try(self, "on_round", self.round)
  if self.gen ~= gen then return end`},
	{"reason_empty", "lode/std/encounter.lua",
		`return self:finish("empty")`,
		`return self:finish("x")`},
	{"reason_error", "lode/std/encounter.lua",
		`self:finish("error")`,
		`self:finish("x")`},
	{"reason_dropped", "lode/std/encounter.lua",
		`pcall(self.on_end, self, reason)`,
		`pcall(self.on_end, self)`},
	{"on_round_arg", "lode/std/encounter.lua",
		`try(self, "on_round", self.round)`,
		`try(self, "on_round", self.round - 1)`},
	{"on_join_arg", "lode/std/encounter.lua",
		`try(self, "on_join", f)`,
		`try(self, "on_join", nil)`},
	{"on_end_text", "lode/std/encounter.lua",
		`"The fight is over.\n"`,
		`"The fight ends.\n"`},
	{"on_speed_text", "lode/std/encounter.lua",
		`"The fight quickens.\n"`,
		`"The fight speeds up.\n"`},
	{"on_refused_text", "lode/std/encounter.lua",
		`"You are already in a fight.\n"`,
		`"You are in a fight.\n"`},
	{"false_action", "lode/std/encounter.lua",
		`if action == nil then`,
		`if not action then`},
	{"add_no_objectp", "lode/std/encounter.lua",
		`if not objectp(f) then return false, "not a fighter" end`,
		``},
	{"hook_back_no_actor_check", "lode/std/encounter.lua",
		`        try(self, "on_back", f)
        if self.gen ~= gen then return end
        if not (objectp(f) and self:has(f)) then break end -- a hook removed or destroyed the actor (R82)`,
		`        try(self, "on_back", f)
        if self.gen ~= gen then return end
`},
	{"hook_default_no_actor_check", "lode/std/encounter.lua",
		`        action = try(self, "default_action", f) -- a game's default may raise too (S17)
        if self.gen ~= gen then return end
        if not (objectp(f) and self:has(f)) then break end -- a hook removed or destroyed the actor (R82)`,
		`        action = try(self, "default_action", f) -- a game's default may raise too (S17)
        if self.gen ~= gen then return end
`},
	{"resolve_no_running_guard", "lode/std/encounter.lua",
		`function Enc:resolve()
  if not self.running then return end`,
		`function Enc:resolve()`},
	// The std defaults, seen through a "plain" encounter that overrides none of them.
	{"default_mode_slow", "lode/std/encounter.lua",
		`self.mode = "two-speed" -- or`,
		`self.mode = "slow" -- or`},
	{"in_melee_default_true", "lode/std/encounter.lua",
		`function Enc:in_melee(f) return false end`,
		`function Enc:in_melee(f) return true end`},
	{"pace_default_5", "lode/std/encounter.lua",
		`if not (objectp(f) and f.is_player) then return nil end`,
		`if not (objectp(f) and f.is_player) then return 5 end`},
	{"act_default_acts", "lode/std/encounter.lua",
		`function Enc:act(f, action) end`,
		`function Enc:act(f, action) self:finish("x") end`},
	{"on_round_default_tells", "lode/std/encounter.lua",
		`function Enc:on_round(n) end`,
		`function Enc:on_round(n) self:tell_all("Round.\n") end`},
	{"on_join_default_tells", "lode/std/encounter.lua",
		`function Enc:on_join(f) end`,
		`function Enc:on_join(f) self:tell_all("Joined.\n") end`},
	// try used to return `ok and res or nil`, which turned an action of false into nil.
	{"try_false_to_nil", "lode/std/encounter.lua",
		`if ok then return res end -- false stays false`,
		`if ok then return res or nil end -- false stays false`},
	// A fighter with no tell method hears nothing and must not make a hook raise.
	{"tell_all_no_tellcheck", "lode/std/encounter.lua",
		`if objectp(f) and f.tell then f:tell(text) end`,
		`if objectp(f) then f:tell(text) end`},
	{"refused_no_tellcheck", "lode/std/encounter.lua",
		`if objectp(f) and f.tell then f:tell("You are already in a fight.\n") end`,
		`if objectp(f) then f:tell("You are already in a fight.\n") end`},
	// The words of the pace message go to screen-reader players: all of them are compared.
	{"pace_text", "lode/std/encounter.lua",
		`"Rounds now last at least "`,
		`"Rounds will last at least "`},
	{"pace_text_tail", "lode/std/encounter.lua",
		`unit .. ".\n"`,
		`unit .. "!\n"`},
	// A hook that raises is logged: it is the builder's only clue (S17).
	{"try_no_log", "lode/std/encounter.lua",
		`  log("encounter " .. m .. " failed in " .. object_name(self) .. ": " .. tostring(res))
`,
		``},
	{"on_end_no_log", "lode/std/encounter.lua",
		`log("encounter on_end failed in " .. object_name(self) .. ": " .. tostring(err))`,
		`local _ = err`},
	{"on_refused_no_log", "lode/std/encounter.lua",
		`log("encounter on_refused failed in " .. object_name(self) .. ": " .. tostring(err))`,
		`local _ = err`},
	// on_pace is called with self.floor already the new floor (the PRD is silent; the law pins it).
	{"floor_after_hook", "lode/std/encounter.lua",
		`    self.floor = floor
    try(self, "on_pace", floor)`,
		`    try(self, "on_pace", floor)
    self.floor = floor`},
	// A pace that is not a positive number is no pace (R28): a string even when it reads as a number, true, a table.
	{"pace_type_unchecked", "lode/std/encounter.lua",
		`ok and type(p) == "number" and p > 0`,
		`ok and p and p > 0`},
	{"pace_tonumber", "lode/std/encounter.lua",
		`if ok and type(p) == "number" and p > 0 then top = math.max(top, math.min(p, cap)) end`,
		`local n = tonumber(p) if ok and n and n > 0 then top = math.max(top, math.min(n, cap)) end`},
	// finish() with no reason: on_end is given nil.
	{"n_finish_reason_nil", "lode/std/encounter.lua",
		`pcall(self.on_end, self, reason)`,
		`pcall(self.on_end, self, reason or "end")`},
	// The log line of a hook that raised names the hook, the encounter and the error: the builder's only clue.
	{"try_log_no_name", "lode/std/encounter.lua",
		`object_name(self) .. ": " .. tostring(res)`,
		`"x" .. ": " .. tostring(res)`},
	{"try_log_no_error", "lode/std/encounter.lua",
		`object_name(self) .. ": " .. tostring(res)`,
		`object_name(self) .. ": "`},
	{"on_end_log_no_name", "lode/std/encounter.lua",
		`"encounter on_end failed in " .. object_name(self)`,
		`"encounter on_end failed in " .. "x"`},
	{"on_refused_log_no_name", "lode/std/encounter.lua",
		`"encounter on_refused failed in " .. object_name(self)`,
		`"encounter on_refused failed in " .. "x"`},
	// Answers of the wrong type from length and pace_cap, and lengths and caps of nothing or less.
	// Killed by the 60 s child timeout, not by an assertion: with no floor of one second a round of 0 length
	// runs again at once and the clock never moves.
	{"arm_no_min_second", "lode/std/encounter.lua",
		`math.max(1, self:round_len(self.speed))`,
		`self:round_len(self.speed)`},
	{"arm_min_two_seconds", "lode/std/encounter.lua",
		`math.max(1, self:round_len(self.speed))`,
		`math.max(2, self:round_len(self.speed))`},
	{"cap_junk_defaults", "lode/std/encounter.lua",
		`local cap, top = self:pace_cap(), 0`,
		`local cap, top = tonumber(self:pace_cap()) or 20, 0`},
	{"length_junk_defaults", "lode/std/encounter.lua",
		`math.max(self:length(speed), self.floor)`,
		`math.max(tonumber(self:length(speed)) or 6, self.floor)`},
	{"cap_abs", "lode/std/encounter.lua",
		`math.max(top, math.min(p, cap))`,
		`math.max(top, math.min(p, math.abs(cap)))`},
	// calm_rounds 0 slows a fast fight in the round it sees melee: the lib's behaviour, pinned.
	{"calm_zero_ignored", "lode/std/encounter.lua",
		`type(calm) == "number" and self.quiet >= calm`,
		`type(calm) == "number" and calm > 0 and self.quiet >= calm`},

	// The saved pace, the gone fighter and the line each is told in (U3: R28, R60, R62, "Leaving or disconnecting").
	{"pace_pref_ignored", "lode/std/encounter.lua",
		`return secs > 0 and secs or nil`,
		`return nil`},
	{"pace_pref_wrong_name", "lode/std/encounter.lua",
		`local secs = Prefs.get(f, "pace")`,
		`local secs = Prefs.get(f, "brief") and 5 or 0`},
	{"set_pace_npc_ok", "lode/std/encounter.lua",
		`function Enc.set_pace(f, secs)
  if not (objectp(f) and f.is_player) then`,
		`function Enc.set_pace(f, secs)
  if not objectp(f) then`},
	{"set_pace_string_ok", "lode/std/encounter.lua",
		`if type(secs) ~= "number" then return false, "Use a whole number from 0 to 20." end`,
		``},
	{"pref_max_raised", "lode/master.lua",
		`Prefs.define("pace", { type = "int", min = 0, max = 20, default = 0,`,
		`Prefs.define("pace", { type = "int", min = 0, max = 99, default = 0,`},
	{"pref_min_lowered", "lode/master.lua",
		`Prefs.define("pace", { type = "int", min = 0, max = 20, default = 0,`,
		`Prefs.define("pace", { type = "int", min = -9, max = 20, default = 0,`},
	{"pref_default_5", "lode/master.lua",
		`Prefs.define("pace", { type = "int", min = 0, max = 20, default = 0,`,
		`Prefs.define("pace", { type = "int", min = 0, max = 20, default = 5,`},
	{"present_inverted", "lode/std/encounter.lua",
		`function Enc:present(f) return f.linkdead ~= true end`,
		`function Enc:present(f) return f.linkdead == true end`},
	{"gone_pace_counts", "lode/std/encounter.lua",
		`if objectp(f) and self:present(f) ~= false then`,
		`if objectp(f) then`},
	{"gone_uses_choice", "lode/std/encounter.lua",
		`      if gone then -- holds position: a choice made before is not used
        action = nil
`,
		`      if gone then -- holds position: a choice made before is not used
`},
	{"gone_does_not_act", "lode/std/encounter.lua",
		`      try(self, "act", f, action)
      if self.gen ~= gen then return end
      if gone and`,
		`      if not gone then try(self, "act", f, action) end
      if self.gen ~= gen then return end
      if gone and`},
	{"missed_not_counted", "lode/std/encounter.lua",
		`self.missed[f] = (self.missed[f] or 0) + 1`,
		`self.missed[f] = 1`},
	{"absent_told_every_round", "lode/std/encounter.lua",
		`if self.missed[f] == 1 then
          try(self, "on_absent", f)`,
		`if self.missed[f] >= 1 then
          try(self, "on_absent", f)`},
	{"absent_not_told", "lode/std/encounter.lua",
		`          try(self, "on_absent", f)
          if self.gen ~= gen then return end
        end
      elseif`,
		`          if self.gen ~= gen then return end
        end
      elseif`},
	{"back_not_told", "lode/std/encounter.lua",
		`        self.missed[f] = nil
        try(self, "on_back", f)`,
		`        self.missed[f] = nil`},
	{"back_count_kept", "lode/std/encounter.lua",
		`        self.missed[f] = nil
        try(self, "on_back", f)`,
		`        try(self, "on_back", f)`},
	{"drop_off_by_one", "lode/std/encounter.lua",
		`(self.missed[f] or 0) >= most then`,
		`(self.missed[f] or 0) > most then`},
	{"drop_not_removed", "lode/std/encounter.lua",
		`          self:remove(f)
          try(self, "on_dropped", f)`,
		`          try(self, "on_dropped", f)`},
	{"drop_not_told", "lode/std/encounter.lua",
		`          self:remove(f)
          try(self, "on_dropped", f)
          if self.gen ~= gen then return end`,
		`          self:remove(f)
          if self.gen ~= gen then return end`},
	{"drop_limit_type_unchecked", "lode/std/encounter.lua",
		`if type(most) == "number" and (self.missed[f] or 0) >= most then`,
		`if (self.missed[f] or 0) >= (most or 0) then`},
	// The answer of present is only false when the fighter is gone (the doc: any other answer, nil too, means
	// it is there). The law gives it nil, 0 and a string for a dead link, and a link field that is not true.
	{"h01_present_truthy", "lode/std/encounter.lua",
		`function Enc:present(f) return f.linkdead ~= true end`,
		`function Enc:present(f) return not f.linkdead end`},
	{"h02_floor_present_true_only", "lode/std/encounter.lua",
		`if objectp(f) and self:present(f) ~= false then`,
		`if objectp(f) and self:present(f) == true then`},
	{"h03_play_gone_not_here", "lode/std/encounter.lua",
		`local action, gone = self.pending[f], here == false`,
		`local action, gone = self.pending[f], not here`},
	{"h06_drop_no_has", "lode/std/encounter.lua",
		`if gone and objectp(f) and self:has(f) then`,
		`if gone and objectp(f) then`},
	{"h07_drop_no_objectp", "lode/std/encounter.lua",
		`if gone and objectp(f) and self:has(f) then`,
		`if gone and self:has(f) then`},
	{"h11_set_pace_no_objectp", "lode/std/encounter.lua",
		`if not (objectp(f) and f.is_player) then return false, "Only players have a pace." end`,
		`if not f.is_player then return false, "Only players have a pace." end`},
	{"h37_back_before_clear", "lode/std/encounter.lua",
		`        self.missed[f] = nil
        try(self, "on_back", f)`,
		`        try(self, "on_back", f)
        self.missed[f] = nil`},
	{"drop_limit_hardcoded", "lode/std/encounter.lua",
		`local most = try(self, "absent_rounds")`,
		`local most = 3`},
	{"drop_limit_default_2", "lode/std/encounter.lua",
		`function Enc:absent_rounds() return 3 end`,
		`function Enc:absent_rounds() return 2 end`},
	{"remove_missed_kept", "lode/std/encounter.lua",
		`self.pending[f], self.fresh[f], self.missed[f] = nil, nil, nil`,
		`self.pending[f], self.fresh[f] = nil, nil`},
	{"finish_missed_kept", "lode/std/encounter.lua",
		`self.fighters, self.pending, self.fresh, self.missed = {}, {}, {}, {} -- an ended`,
		`self.fighters, self.pending, self.fresh = {}, {}, {} -- an ended`},
	{"tell_others_tells_self", "lode/std/encounter.lua",
		`if f ~= who and objectp(f) and f.tell then`,
		`if objectp(f) and f.tell then`},
	{"tell_others_no_tellcheck", "lode/std/encounter.lua",
		`if f ~= who and objectp(f) and f.tell then f:tell(text) end`,
		`if f ~= who and objectp(f) then f:tell(text) end`},
	{"absent_text_countdown", "lode/std/encounter.lua",
		`"A fighter has gone quiet.\n"`,
		`"A fighter has gone quiet. Two rounds left.\n"`},
	{"back_text", "lode/std/encounter.lua",
		`"A fighter is back.\n"`,
		`"A fighter is back now.\n"`},
	{"dropped_text", "lode/std/encounter.lua",
		`"A fighter has left the fight.\n"`,
		`"A fighter has left.\n"`},
	{"present_unprotected", "lode/std/encounter.lua",
		`local here = try(self, "present", f)`,
		`local here = self:present(f)`},
	{"present_gen_unchecked", "lode/std/encounter.lua",
		`      local here = try(self, "present", f)
      if self.gen ~= gen then return end`,
		`      local here = try(self, "present", f)`},
	{"on_absent_gen_unchecked", "lode/std/encounter.lua",
		`          try(self, "on_absent", f)
          if self.gen ~= gen then return end`,
		`          try(self, "on_absent", f)`},
	{"on_back_gen_unchecked", "lode/std/encounter.lua",
		`        try(self, "on_back", f)
        if self.gen ~= gen then return end`,
		`        try(self, "on_back", f)`},
	{"on_dropped_gen_unchecked", "lode/std/encounter.lua",
		`          try(self, "on_dropped", f)
          if self.gen ~= gen then return end`,
		`          try(self, "on_dropped", f)`},
	{"absent_rounds_gen_unchecked", "lode/std/encounter.lua",
		`        local most = try(self, "absent_rounds")
        if self.gen ~= gen then return end`,
		`        local most = try(self, "absent_rounds")`},
}

// Mutants of the metrics. EncounterLaw does not read metrics, so TestEncounterMetrics must fail for each.
var encMetricMutants = []encMutant{
	{"metric_hook_errors_dropped", "lode/std/encounter.lua",
		`  count("encounter_hook_errors", m)
`, ``},
	{"metric_started_dropped", "lode/std/encounter.lua",
		`  count("encounter_started")
`, ``},
	{"metric_ended_label_fixed", "lode/std/encounter.lua",
		`ENDS[reason] and reason or "other"`, `"other"`},
	{"metric_ended_label_open", "lode/std/encounter.lua",
		`ENDS[reason] and reason or "other"`, `reason or "other"`},
	{"metric_rounds_dropped", "lode/std/encounter.lua",
		`  pcall(metric_observe, "encounter_rounds", self.round)`, `  local _ = self.round`},
	{"metric_join_refused_dropped", "lode/std/encounter.lua",
		`      count("encounter_join_refused")
`, ``},
	{"metric_absent_dropped", "lode/std/encounter.lua",
		`          count("encounter_presence", "absent")
`, ``},
	{"metric_back_dropped", "lode/std/encounter.lua",
		`        count("encounter_presence", "back")
`, ``},
	{"metric_dropped_dropped", "lode/std/encounter.lua",
		`          count("encounter_presence", "dropped")
`, ``},
	{"metric_destroyed_dropped", "lode/std/encounter.lua",
		`      count("encounter_presence", "destroyed")
`, ``},
	{"metric_fighters_claim_dropped", "lode/daemons/encounters.lua",
		`  self.map[f] = enc
  gauge(self)`, `  self.map[f] = enc`},
	{"metric_fighters_release_dropped", "lode/daemons/encounters.lua",
		`    self.map[f] = nil
    gauge(self)`, `    self.map[f] = nil`},
}

var encMutantOnce sync.Once

func init() { // the child process of TestEncounterMutants: break the copy the law boots from
	name := os.Getenv("ENCOUNTER_MUTANT")
	if name == "" {
		return
	}
	arMutate = func(dir string) {
		encMutantOnce.Do(func() {
			for _, m := range append(append([]encMutant{}, encMutants...), encMetricMutants...) {
				if m.name != name {
					continue
				}
				p := dir + "/" + m.file
				src, err := os.ReadFile(p)
				if err != nil || strings.Count(string(src), m.old) != 1 {
					panic("mutant " + name + " does not apply once to " + m.file)
				}
				if err := os.WriteFile(p, []byte(strings.Replace(string(src), m.old, m.new, 1)), 0o600); err != nil {
					panic(err)
				}
				return
			}
			panic("no mutant " + name)
		})
	}
}

// runMutant runs one test in a child process with the mutant applied, and says whether it failed.
func runMutant(t *testing.T, exe, test, name string) {
	t.Helper()
	cmd := exec.Command(exe, "-test.run", test, "-test.count=1", "-test.timeout=60s") // a mutant that never lets the clock move is caught by the timeout
	cmd.Env = append(os.Environ(), "ENCOUNTER_MUTANT="+name, "ENCOUNTER_MUTATE=")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Errorf("%s passed with %s broken", test, name)
	} else if strings.Contains(string(out), "does not apply once") {
		t.Errorf("mutant %s no longer applies to the lib: %s", name, out)
	}
}

// TestEncounterMutants runs the law once for each mutant and fails for each one the law lets pass.
func TestEncounterMutants(t *testing.T) {
	if os.Getenv("ENCOUNTER_MUTATE") == "" {
		t.Skip("set ENCOUNTER_MUTATE=1 (just mutate-encounter) to run the mutants")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sem := make(chan struct{}, 3)
	for _, m := range encMutants {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			sem <- struct{}{}
			defer func() { <-sem }()
			runMutant(t, exe, "^TestEncounterLaw$", m.name)
		})
	}
	for _, m := range encMetricMutants {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			sem <- struct{}{}
			defer func() { <-sem }()
			runMutant(t, exe, "^TestEncounterMetrics$", m.name)
		})
	}
}
