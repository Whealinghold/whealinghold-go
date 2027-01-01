# Your first hour

Build a small game in about an hour. You add two rooms, an item, an NPC and a
command, change a setting, and check the game.

1. Start the server: `just serve`. Connect with `telnet localhost 4000` and
   type `new`. The first account owns the game.
2. Add rooms in `game/domains/town/`: `return room { name = ..., desc = ...,
   exits = { north = "market" } }`. Set `start` in `game/config/world.lua`.
3. Add an item in `game/domains/town/items/`: `return item { ... }`. A room
   makes it with `spawn = { { "game/domains/town/items/lantern" } }`.
4. Add an NPC: `return npc { name = ..., desc = ..., talk = { ... } }`.
5. Add a command in `game/cmds/players/`: `return command { run = function(self,
   who, rest) who:show("You wave.\n") end }`. The file name is the word.
6. Change a setting: `game/config/<name>.lua` with the keys you change.
7. Run `just check-game`. It lists every problem, one sentence each.

The server reads a file when it first needs it. After an edit, stop the
server and start it again.

See `doc/lib/first-hour.md`. Topics: `help rooms`, `help items`, `help npcs`,
`help commands`, `help extending`, `help check`.
