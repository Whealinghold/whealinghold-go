package luart

import "testing"

// Commands live in cmds/<role>s/ and a role runs its own folder and every lower one
// (doc/lib/commands.md). The first account is a site_owner, the next a player.
func roleWorld(t *testing.T) *world {
	cmd := func(body string) string {
		return `local Command = inherit("lode/cmds/command")
local C = setmetatable({}, { __index = Command })
` + body + `
return C`
	}
	return newWorld(t, "", map[string]string{
		"lode/defaults/world.lua": `return { start = "areas/t/hall" }`,
		"areas/t/hall.lua":        `return room { name = "Hall", desc = "A bare hall." }`,
		"game/cmds/players/hail.lua": cmd(`C.aliases = { "hi" }
function C:run(who, rest) who:show("Hail " .. rest .. "!\n") end`),
		"game/cmds/moderators/silence.lua": cmd(`function C:run(who) who:show("Silenced.\n") end`),
		"game/cmds/site_owners/wipe.lua":   cmd(`function C:run(who) who:show("Wiped.\n") end`),
		// a game file may not take a shipped verb, and a bad name or a stray class is skipped
		"game/cmds/players/look.lua":     cmd(`function C:run(who) who:show("HIJACKED\n") end`),
		"game/cmds/players/bad-name.lua": cmd(``),
		"game/cmds/players/plain.lua":    `return {}`,
	})
}

func TestCommandsByRole(t *testing.T) {
	w := roleWorld(t)
	w.join(1, "alice", "alice", true) // site_owner
	w.join(2, "bob", "bob", true)     // player
	w.take(1)
	w.take(2)

	w.line(2, "hail world")
	w.expect(2, "Hail world!")
	w.line(2, "hi there")
	w.expect(2, "Hail there!") // an alias
	w.line(2, "look")
	w.expectNot(2, "HIJACKED")
	w.line(2, "silence")
	w.expectNot(2, "Silenced") // above bob's role: chat, not a command
	w.line(2, "wipe")
	w.expectNot(2, "Wiped")

	w.line(1, "silence")
	w.expect(1, "Silenced.") // alice outranks the moderator folder
	w.line(1, "wipe")
	w.expect(1, "Wiped.")
	w.line(1, "hail all")
	w.expect(1, "Hail all!") // and still has the player folder
}

func TestDirectionsAndAloneVerbsStillWork(t *testing.T) {
	w := roleWorld(t)
	w.join(1, "alice", "alice", true)
	w.take(1)
	w.line(1, "north")
	w.expect(1, "") // no exit here: a refusal, not chat
	w.line(1, "i think so")
	w.expectNot(1, "You are carrying") // inventory only alone: this is chat
	w.line(1, "i")
	w.expect(1, "You are carrying nothing.")
	w.line(1, "equipment now")
	w.expectNot(1, "You are wearing")
}

// A command with a syntax gets its text split into parts (lode/util/args.lua).
func TestCommandSyntax(t *testing.T) {
	w := newWorld(t, "", map[string]string{
		"lode/defaults/world.lua": `return { start = "areas/t/hall" }`,
		"areas/t/hall.lua":        `return room { name = "Hall", desc = "A bare hall." }`,
		"game/cmds/players/cast.lua": `local Command = inherit("lode/cmds/command")
local C = setmetatable({}, { __index = Command })
C.syntax = { first = "spell", words = { at = "target", with = "extra" }, need = { "spell" } }
function C:run(who, _, ctx)
  local a = ctx.args
  who:show(string.format("spell=%s target=%s extra=%s\n", tostring(a.spell), tostring(a.target), tostring(a.extra)))
end
return C`,
	})
	w.join(1, "alice", "alice", true)
	w.take(1)
	for line, want := range map[string]string{
		"cast enchant armour at heavy belt with protection": "spell=enchant armour target=heavy belt extra=protection",
		"cast enchant armour":                               "spell=enchant armour target=nil extra=nil",
		"CAST Enchant Armour AT heavy belt":                 "spell=Enchant Armour target=heavy belt extra=nil",
		"cast shield with ward at me":                       "spell=shield target=me extra=ward",
		"cast":                                              "Usage: cast <spell> [at <target>] [with <extra>]",
		"cast at belt":                                      "Usage: cast <spell>",
		"cast heal at":                                      "Nothing after 'at'.",
		"cast heal at me at you":                            "'at' twice.",
	} {
		w.line(1, line)
		w.expect(1, want)
	}
}
