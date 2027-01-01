package luart

import (
	"os"
	"os/exec"
	"slices"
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
		`self.fighters, self.pending, self.fresh, self.missed = {}, {}, {}, {}
end

function Enc:finish`,
		`self.missed = {}
end

function Enc:finish`},
	{"finish_gen_not_bumped", "lode/std/encounter.lua",
		`self.gen = self.gen + 1`,
		`self.gen = self.gen`},
	{"finish_timer_kept", "lode/std/encounter.lua",
		`if self.timer then remove_call_out(self.timer) end
  count("encounter_ended"`,
		`count("encounter_ended"`},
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
		`self.pending, self.fresh, self.missed, self.rep = {}, {}, {}, nil
  local gen`,
		`self.rep = nil
  local gen`},
	{"add_fresh_always", "lode/std/encounter.lua",
		`if self.running and not self.resolving then`,
		`if self.running then`},
	{"add_fresh_never", "lode/std/encounter.lua",
		`if self.running and not self.resolving then self.fresh[f] = true end`,
		``},
	{"add_not_appended", "lode/std/encounter.lua",
		`  self.fighters[#self.fighters + 1] = f
  if objectp`,
		`  if objectp`},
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
		`remove_call_out(guard)
  self.resolving = false`,
		`remove_call_out(guard)`},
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
		`count("encounter_hook_errors", m)
  self:finish("error")`,
		`count("encounter_hook_errors", m)`},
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
  gauge(self)
  return true`,
		`gauge(self)
  return true`},
	{"d_claim_no_other", "lode/daemons/encounters.lua",
		`return false, e end`,
		`return false end`},
	{"calm_off_by_one", "lode/std/encounter.lua",
		`self.quiet >= math.max(1, calm)`,
		`self.quiet > math.max(1, calm)`},
	{"calm_hardcoded", "lode/std/encounter.lua",
		`self.quiet >= math.max(1, calm)`,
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
		`if objectp(f) and f.tell then say(f, text) end`,
		`if f.tell then say(f, text) end`},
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
		`count("encounter_hook_errors", m)
  self:finish("error")`,
		`count("encounter_hook_errors", m)
  self:finish("x")`},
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
		`if ok then return res, why end -- false stays false`,
		`if ok then return res or nil, why end -- false stays false`},
	// A fighter with no tell method hears nothing and must not make a hook raise.
	{"tell_all_no_tellcheck", "lode/std/encounter.lua",
		`if objectp(f) and f.tell then say(f, text) end`,
		`if objectp(f) then say(f, text) end`},
	{"refused_no_tellcheck", "lode/std/encounter.lua",
		`if objectp(f) and f.tell then say(f, "You are already in a fight.\n") end`,
		`if objectp(f) then say(f, "You are already in a fight.\n") end`},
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
	// calm_rounds 0 is read as never slowing: the law must fail (0 counts as 1, R97).
	{"calm_zero_ignored", "lode/std/encounter.lua",
		`type(calm) == "number" and self.quiet >= math.max(1, calm)`,
		`type(calm) == "number" and calm > 0 and self.quiet >= math.max(1, calm)`},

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
          count("encounter_presence", "absent")`,
		`if self.missed[f] >= 1 then
          count("encounter_presence", "absent")`},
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
        count("encounter_presence", "back")
        try(self, "on_back", f)`,
		`        self.missed[f] = nil
        count("encounter_presence", "back")`},
	{"back_count_kept", "lode/std/encounter.lua",
		`        self.missed[f] = nil
        count("encounter_presence", "back")
        try(self, "on_back", f)`,
		`        count("encounter_presence", "back")
        try(self, "on_back", f)`},
	{"drop_off_by_one", "lode/std/encounter.lua",
		`(self.missed[f] or 0) >= most then`,
		`(self.missed[f] or 0) > most then`},
	{"drop_not_removed", "lode/std/encounter.lua",
		`          self:remove(f)
          count("encounter_presence", "dropped")`,
		`          count("encounter_presence", "dropped")`},
	{"drop_not_told", "lode/std/encounter.lua",
		`          try(self, "on_dropped", f)
          if self.gen ~= gen then return end`,
		`          if self.gen ~= gen then return end`},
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
        count("encounter_presence", "back")
        try(self, "on_back", f)`,
		`        count("encounter_presence", "back")
        try(self, "on_back", f)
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
		`self.fighters, self.pending, self.fresh, self.missed = {}, {}, {}, {}
end

function Enc:finish`,
		`self.fighters, self.pending, self.fresh = {}, {}, {}
end

function Enc:finish`},
	{"tell_others_tells_self", "lode/std/encounter.lua",
		`if f ~= who and objectp(f) and f.tell then`,
		`if objectp(f) and f.tell then`},
	{"tell_others_no_tellcheck", "lode/std/encounter.lua",
		`if f ~= who and objectp(f) and f.tell then say(f, text) end`,
		`if f ~= who and objectp(f) then say(f, text) end`},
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

// Mutants of the last pass (R97 to R100), killed by the unit tests named in encUnitTests as well as by the law.
// Not listed, because the lib does the same with or without them: the guard's remove_call_out alone, and the
// check of self.resolving in broke alone. A guard left pending runs after the round and finds it not in
// progress; each one covers for the other, so they are mutated together (guard_kept_and_unchecked).
const encUnitTests = "^TestEncounter(BrokenRound|TimedOutRound|FinishUnstarted|CalmZero|PaceLimitRaised)$"

var encUnitMutants = []encMutant{
	{"calm_zero_unclamped", "lode/std/encounter.lua",
		`self.quiet >= math.max(1, calm)`,
		`self.quiet >= calm`},
	{"unstarted_finish_noop", "lode/std/encounter.lua",
		`if not self.running then -- never started, or over: let the fighters go, silently (R98)
    self:release_all()
    return
  end`,
		`if not self.running then return end`},
	{"unstarted_finish_tells", "lode/std/encounter.lua",
		`  if not self.running then -- never started, or over: let the fighters go, silently (R98)
    self:release_all()`,
		`  if not self.running then -- never started, or over: let the fighters go, silently (R98)
    pcall(self.on_end, self)
    self:release_all()`},
	{"guard_not_armed", "lode/std/encounter.lua",
		`local guard = call_out(self, "broke", 0)`,
		`local guard = call_out(self, "broke", 1e9)`},
	{"broke_without_finish", "lode/std/encounter.lua",
		`  count("encounter_hook_errors", "round")
  self:finish("error")`,
		`  count("encounter_hook_errors", "round")`},
	{"guard_kept_and_unchecked", "lode/std/encounter.lua",
		`  remove_call_out(guard)
  self.resolving = false
end

-- The guard of a round that did not come back (R99). A round that did is not in progress: no-op.
function Enc:broke()
  if not self.resolving then return end`,
		`  self.resolving = false
end

-- The guard of a round that did not come back (R99). A round that did is not in progress: no-op.
function Enc:broke()`},
	{"pace_cap_default_raised", "lode/std/encounter.lua",
		`function Enc:pace_cap() return 20 end`,
		`function Enc:pace_cap() return 25 end`},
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

// Mutants of the round report (lode/util/report.lua and the clock's hook), killed by ReportLaw or the unit tests named
// in repTests. EncounterLaw does not see them: its fighters skip the report lines.
const repTests = "^(TestReportLaw|TestReportBudget|TestReportConfig|TestReportOrderAndCut|TestReportWidthAndReader|" +
	"TestReportFloorAndHintLimit|TestReportRefuses|TestReportEscapesArgs|TestReportCheck|TestEncounterReports|TestEncounterReportHook|" +
	"TestEncounterReportClearedOnStart|TestEncounterPresenceOutsideReport|TestEncounterPresenceDuringCutReport|" +
	"TestEncounterPresenceLinesWrap|TestEncounterShippedLinesAreShort|TestReaderKit|TestReaderKitRules|TestChooseAnswers|TestKeptReports|TestChooseCommand|TestTimeLeft|TestLeftCommand|" +
	"TestLastAndReportCommands|TestReportFullText)$"

// Not listed: the report that fits although events were over the cap of 200. It needs a budget of 202 words or
// more, and the shipped rate gives that only for rounds of 68 seconds.
const repFile = "lode/util/report.lua"

var repMutants = []encMutant{
	// choosing (R68), the kept reports (R67), the time on request (R69) and the full text (R66)
	{"choice_check_skipped", "lode/std/encounter.lua", `  if ok ~= true then
    say(f, type(why)`, `  if false then
    say(f, type(why)`},
	{"choice_change_unsaid", "lode/std/encounter.lua",
		`if self.pending[f] ~= nil then line =`, `if false then line =`},
	{"choice_line_unescaped", "lode/std/encounter.lua", `.. escape(action) ..`, `.. action ..`},
	{"left_soon_missed", "lode/std/encounter.lua", `if n <= 1 then return "The round ends`, `if n <= 0 then return "The round ends`},
	{"left_when_ended", "lode/std/encounter.lua", `if not self.running or not self.ends then return nil end`, `if not self.ends then return nil end`},
	{"keep_any_fighter", "lode/std/encounter.lua",
		`if not (sent and objectp(f) and f.is_player) then return end`, `if not sent then return end`},
	{"keep_unbounded", "lode/std/encounter.lua", `if #k.list > KEEP then`, `if false then`},
	{"keep_survives_next_fight", "lode/std/encounter.lua",
		`  if objectp(f) then f.kept_reports = nil end`, `  if false then f.kept_reports = nil end`},
	{"full_report_cut", repFile, `if o.full or (self.over == 0`, `if (self.over == 0`},
	{"full_report_hint", repFile, `(hint ~= "" and not o.full) and`, `hint ~= "" and`},
	// the reader test kit hears which tells are the builder's and the clock's (S61): without the tag, all text is "own"
	{"kit_report_not_tagged", repFile, `  if Report.sink then Report.sink(f, "report") end`, `  if false then Report.sink(f, "report") end`},
	{"kit_notice_not_tagged", "lode/std/encounter.lua", `if Enc.sink then Enc.sink(f, "notice") end`, `if false then Enc.sink(f, "notice") end`},
	// a notice line (presence, end, speed, pace, refusal) is wrapped to a player's window (R71), and only a player's
	{"notice_all_not_wrapped", "lode/std/encounter.lua",
		"    if objectp(f) and f.tell then say(f, text) end\n  end\nend\n\nfunction Enc:tell_others",
		"    if objectp(f) and f.tell then f:tell(text) end\n  end\nend\n\nfunction Enc:tell_others"},
	{"notice_others_not_wrapped", "lode/std/encounter.lua",
		"if f ~= who and objectp(f) and f.tell then say(f, text) end", "if f ~= who and objectp(f) and f.tell then f:tell(text) end"},
	{"notice_refusal_not_wrapped", "lode/std/encounter.lua",
		`say(f, "You are already in a fight.\n")`, `f:tell("You are already in a fight.\n")`},
	{"notice_wrapped_for_all", "lode/std/encounter.lua",
		"if f.is_player and f.id ~= nil then\n    local ok, w = pcall(Text.wrap_for", "if f.id ~= nil then\n    local ok, w = pcall(Text.wrap_for"},
	{"rep_floor_dropped", repFile,
		`return math.max(FLOOR, c.floor_words, math.ceil(c.words_per_second * scale * secs))`,
		`return math.ceil(c.words_per_second * scale * secs)`},
	{"rep_floor_scaled", repFile,
		`return math.max(FLOOR, c.floor_words, math.ceil(c.words_per_second * scale * secs))`,
		`return scale * math.max(FLOOR, c.floor_words, math.ceil(c.words_per_second * secs))`},
	{"rep_budget_floor_not_ceil", repFile,
		`math.ceil(c.words_per_second * scale * secs)`, `math.floor(c.words_per_second * scale * secs)`},
	{"rep_scale_ignored", repFile,
		`return Prefs.get(who, "report_length")`, `return "normal"`},
	{"rep_header_not_counted_fits", repFile,
		`HEADER_WORDS + sum <= budget`, `sum <= budget`},
	{"rep_header_not_counted_cut", repFile,
		`budget - HEADER_WORDS - TAIL_WORDS - words(hint, reader)`, `budget - TAIL_WORDS - words(hint, reader)`},
	{"rep_tail_not_counted", repFile,
		`budget - HEADER_WORDS - TAIL_WORDS - words(hint, reader)`, `budget - HEADER_WORDS - words(hint, reader)`},
	{"rep_hint_not_counted", repFile,
		`budget - HEADER_WORDS - TAIL_WORDS - words(hint, reader)`, `budget - HEADER_WORDS - TAIL_WORDS`},
	{"rep_listener_rank_dropped", repFile,
		`      if a.mine ~= b.mine then return a.mine end
`, ``},
	{"rep_prio_reversed", repFile,
		`if a.e.prio ~= b.e.prio then return a.e.prio > b.e.prio end`, `if a.e.prio ~= b.e.prio then return a.e.prio < b.e.prio end`},
	{"rep_rank_ties_reversed", repFile,
		`      return a.pos < b.pos`, `      return a.pos > b.pos`},
	{"rep_cut_goes_on", repFile,
		`      if it.w > left then break end -- the first that does not fit ends the list: a short event never jumps ahead
      left = left - it.w
      it.keep = true
      cut = cut + 1`,
		`      if it.w <= left then
        left = left - it.w
        it.keep = true
        cut = cut + 1
      end`},
	{"rep_cut_miscounted", repFile, `cut = total - cut`, `cut = total - cut - 1`},
	{"rep_over_not_counted", repFile, `local total, sum = #items + self.over, 0`, `local total, sum = #items, 0`},
	{"rep_cap_off", repFile, `if #self.events >= MAX_EVENTS then`, `if false then`},
	{"rep_order_group_dropped", repFile,
		`    if a.group ~= b.group then return a.group < b.group end
`, ``},
	{"rep_order_row_dropped", repFile,
		`    if a.row ~= b.row then return a.row < b.row end
`, ``},
	{"rep_order_near_dropped", repFile,
		`    if a.near ~= b.near then return a.near < b.near end
`, ``},
	{"rep_order_ties_reversed", repFile, `    return a.seq < b.seq`, `    return a.seq > b.seq`},
	{"rep_listener_not_first", repFile,
		`  for _, e in ipairs(mine) do out[#out + 1] = { e = e, mine = true } end
  for _, e in ipairs(rest) do out[#out + 1] = { e = e, mine = false } end`,
		`  for _, e in ipairs(rest) do out[#out + 1] = { e = e, mine = false } end
  for _, e in ipairs(mine) do out[#out + 1] = { e = e, mine = true } end`},
	{"rep_about_single_unseen", repFile, `if objectp(about) then return about == listener end`, `if objectp(about) then return false end`},
	{"rep_about_list_unseen", repFile,
		`    if f == listener then return true end`, `    if false then return true end`},
	{"rep_tail_always_plural", repFile,
		`cut == 1 and "%d more event." or "%d more events."`, `"%d more events."`},
	{"rep_tail_dropped", repFile,
		`    lines[#lines + 1] = (hint ~= "" and not o.full) and (tail .. " " .. hint) or tail`, `    lines[#lines + 1] = hint`},
	{"rep_args_not_escaped", repFile,
		`type(a) == "number" and a or escape(tostring(a))`, `type(a) == "number" and a or tostring(a)`},
	{"rep_visual_kept_for_reader", repFile,
		`s = s:gsub("{visual}.-{/visual}", ""):gsub("{reader}(.-){/reader}", "%1")`, `s = s:gsub("{reader}(.-){/reader}", "%1")`},
	{"rep_reader_kept_for_screen", repFile,
		`s = s:gsub("{reader}.-{/reader}", ""):gsub("{visual}(.-){/visual}", "%1")`, `s = s:gsub("{visual}(.-){/visual}", "%1")`},
	{"rep_half_swapped", repFile, `  if reader then
    s = s:gsub("{visual}`, `  if not reader then
    s = s:gsub("{visual}`},
	{"rep_width_sixty_narrow", repFile, `if width and width < 60 then`, `if width and width <= 60 then`},
	{"rep_width_always_lines", repFile, `if width and width < 60 then`, `if true then`},
	{"rep_wrap_skipped", repFile, `  return Text.wrap(text, width), cut`, `  return text, cut`},
	{"rep_empty_wrap_skipped", repFile, `return Text.wrap(header .. " No actions.", width), 0`, `return header .. " No actions.", 0`},
	{"rep_empty_not_said", repFile, `  if total == 0 then`, `  if false then`},
	{"rep_header_no_stop", repFile, `string.format("Round %d.", self.round)`, `string.format("Round %d", self.round)`},
	{"rep_newline_allowed", repFile,
		`  if text:find("\n", 1, true) then bad(e, "a sentence has no newline: one event is one line") end
`, ``},
	{"rep_timer_left_allowed", repFile, `"%d+%s*seconds?%s+left", `, ``},
	{"rep_timer_in_allowed", repFile, `"in%s+%d+%s*seconds?", `, ``},
	{"rep_countdown_allowed", repFile, `"countdown",`, ``},
	{"rep_too_long_allowed", repFile, `if math.max(words(text, true), words(text, false)) > most then`, `if false then`},
	{"rep_limit_off_by_tail", repFile, `.floor_words) - HEADER_WORDS - TAIL_WORDS`, `.floor_words) - HEADER_WORDS`},
	{"rep_empty_sentence_allowed", repFile, `if math.min(words(text, true), words(text, false)) == 0 then`, `if false then`},
	{"rep_prio_unchecked", repFile, `if e[k] ~= nil and type(e[k]) ~= "number" then bad(e, k .. " must be a number") end`, ``},
	{"rep_check_header_unchecked", repFile, `if not first:match("^Round %d+%.") then`, `if false then`},
	{"rep_check_budget_unchecked", repFile, `if n > budget and words(text, false) > budget then`, `if false then`},
	{"rep_check_visual_unchecked", repFile, `if text:find("{visual}", 1, true) and not text:find("{reader}", 1, true) then`, `if false then`},
	{"rep_check_width_unchecked", repFile, `    for line in (text .. "\n"):gmatch("(.-)\n") do
      if Text.width_of(line) > width and line:find("%s") then`,
		`    for line in (text .. "\n"):gmatch("(.-)\n") do
      if false then`},
	{"rep_default_rate", "lode/defaults/report.lua", `words_per_second = 3,`, `words_per_second = 2,`},
	{"rep_default_floor", "lode/defaults/report.lua", `floor_words = 12,`, `floor_words = 14,`},
	{"rep_default_short", "lode/defaults/report.lua", `short = 0.5,`, `short = 1,`},
	{"rep_default_long", "lode/defaults/report.lua", `long = 2 }`, `long = 3 }`},
	{"rep_pref_default_long", "lode/master.lua", `values = { "short", "normal", "long" }, default = "normal",`,
		`values = { "short", "normal", "long" }, default = "long",`},
	{"rep_after_on_round", "lode/std/encounter.lua",
		`  try(self, "report", self.round)
  self.rep = nil
  if self.gen ~= gen then return end
  try(self, "on_round", self.round)`,
		`  try(self, "on_round", self.round)
  try(self, "report", self.round)
  self.rep = nil
  if self.gen ~= gen then return end`},
	{"rep_hook_unguarded", "lode/std/encounter.lua",
		`  try(self, "report", self.round)`, `  pcall(self.report, self, self.round)`},
	{"rep_not_cleared", "lode/std/encounter.lua",
		`  try(self, "report", self.round)
  self.rep = nil
`, `  try(self, "report", self.round)
`},
	{"rep_not_cleared_on_start", "lode/std/encounter.lua",
		`self.pending, self.fresh, self.missed, self.rep = {}, {}, {}, nil`, `self.pending, self.fresh, self.missed = {}, {}, {}`},
	{"rep_empty_round_silent", "lode/std/encounter.lua",
		`  for _, f in ipairs(self.fighters) do Enc.keep(f, r:send(f)) end`, `  if self.rep then for _, f in ipairs(self.fighters) do Enc.keep(f, r:send(f)) end end`},
	{"rep_event_secs_lost", "lode/std/encounter.lua",
		`r.round, r.secs = n, self.secs or 0`, `r.round = n`},
	{"rep_secs_not_kept", "lode/std/encounter.lua",
		`  self.secs = math.max(1, self:round_len(self.speed)) -- kept for the report's word budget: no second call of the hooks
  self.timer = call_out(self, "resolve", self.secs)`,
		`  self.timer = call_out(self, "resolve", math.max(1, self:round_len(self.speed)))`},
	{"rep_round_number_early", "lode/std/encounter.lua",
		`r.round, r.secs = n, self.secs or 0`, `r.secs = self.secs or 0`},
	{"rep_floor_constant_lowered", repFile, `local FLOOR = 12`, `local FLOOR = 10`},
}

func init() { // the child process of TestEncounterMutants: break the copy the law boots from
	name := os.Getenv("ENCOUNTER_MUTANT")
	if name == "" {
		return
	}
	var done sync.Map // the law may boot again from the same copy: break each copy once
	arMutate = func(dir string) {
		if _, again := done.LoadOrStore(dir, true); again {
			return
		}
		for _, m := range slices.Concat(encMutants, encMetricMutants, encUnitMutants, ldMutants, repMutants) {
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
	for _, m := range encUnitMutants {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			sem <- struct{}{}
			defer func() { <-sem }()
			runMutant(t, exe, encUnitTests, m.name)
		})
	}
}

// TestReportMutants runs the report's law and unit tests once for each mutant of the report.
func TestReportMutants(t *testing.T) {
	if os.Getenv("ENCOUNTER_MUTATE") == "" {
		t.Skip("set ENCOUNTER_MUTATE=1 (just mutate-encounter) to run the mutants")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sem := make(chan struct{}, 3)
	for _, m := range repMutants {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			sem <- struct{}{}
			defer func() { <-sem }()
			runMutant(t, exe, repTests, m.name)
		})
	}
}
