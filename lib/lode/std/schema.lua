-- What a builder may write in room { }, item { }, npc { }, area { } and command { } (lode/std/prelude.lua checks it).
-- A field is a type name; a trailing "!" means required. Types: string, number, boolean,
-- strings (a list of strings), species (a name or an inline table), covers (item parts),
-- data (plain data only), exits, spawn, hook (a function; only on_* hooks and the
-- item save hooks may be functions, so data stays data), label (1 to 40 printable characters),
-- ident (a lower case word of at most 32), clockname (an ident that is in the clock registry).
-- unused: a field the layer accepts that the lib never uses. Using one gives a warning (once, when
--   the file loads) with this sentence. Remove the entry when the lib starts to use the field.
-- keep: a field stored under another key, because its own name is also a method (Room:clock()).
return {
  room = {
    base = "lode/std/room",
    fields = {
      name = "string!", desc = "string!", exits = "exits", spawn = "spawn", reset = "number",
      clock = "clockname",
      on_enter = "hook", on_leave = "hook", on_reset = "hook",
    },
    keep = { clock = "_clock" },
  },
  area = {
    base = "lode/std/area",
    fields = { name = "label", world = "ident", owner = "ident", clock = "clockname", game = "data" },
    keep = { name = "_name", world = "_world", owner = "_owner", clock = "_clock", game = "_game" },
  },
  item = {
    base = "lode/std/item",
    fields = {
      name = "string!", desc = "string!", ids = "strings", weight = "number", persist = "boolean",
      covers = "covers", game = "data",
      save_state = "hook", load_state = "hook", on_get = "hook", on_drop = "hook",
    },
  },
  command = {
    base = "lode/cmds/command",
    fields = {
      aliases = "strings", slash = "boolean", perm = "string", needs_room = "boolean", always = "boolean",
      audit = "boolean", syntax = "data", run = "hook!", accepts = "hook",
    },
  },
  npc = {
    base = "lode/std/npc",
    fields = {
      name = "string!", desc = "string!", ids = "strings", species = "species", level = "number", talk = "strings",
      on_greet = "hook", on_tick = "hook",
    },
    unused = { on_tick = "nothing calls this hook yet, so it never runs." },
  },
}
