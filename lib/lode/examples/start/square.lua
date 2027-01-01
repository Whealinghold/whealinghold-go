-- The starting room. Written with the builder prelude (doc/lib/objects.md). This folder is a small
-- complete game: two rooms, an item and an NPC. doc/lib/first-hour.md builds one of your own.
return room {
  name  = "Town Square",
  desc  = "A cobbled square. A {cyan}fountain{/} bubbles in the middle, and a worn road leads off to the north.",
  exits = { north = "lane" },
  spawn = { { "lode/examples/start/guard", max = 1 }, { "lode/examples/start/brass_key", max = 1 } },
  reset = 300, -- seconds between resets; a reset puts back what is missing
}
