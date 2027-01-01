# Your first hour: build a small game

Status: built. Every file in this tutorial is tested: a test writes them and
plays them. Help in the game: `help first-hour`.

You will start the server, add two rooms, an item, a character you do not
play (an NPC), a command and a setting. Then you will check the game. It
takes about an hour.

Some words first.

- **Wheal** is the driver. It is the program that runs the server.
- **Lode** is the standard lib. It is the Lua code in `lib/lode/` that gives
  you rooms, items, NPCs, login, help and more. Never edit it. An upgrade
  replaces it.
- **Your game** is the folder `lib/game/`. Everything you write goes there.
  Lode reads it and lets it change what Lode does.
- A **room** is a place. An **item** is a thing a player can pick up. An
  **NPC** is a character the game plays. A **command** is a word a player
  types.

You need Go, `just` and a telnet client. The steps run in the folder you
cloned. `doc/contributing.md` lists the tools.

## 1. Start the server

```
just serve
```

The server now listens on port 4000. Open a second terminal and connect:

```
telnet localhost 4000
```

1. Type `new`. Choose an account name, then a password twice. The password
   needs at least 10 characters.
2. Choose a name for your character.

The first account on a new game owns the site. Nobody else gets that role
unless you give it (`help promote`).

You arrive in the example game, `lib/lode/examples/start/`: a square with a
guard and a key, and a lane to the north. Type `look`, `get key` and `north`
to try it. It is a small complete game. Read its four files when you want an
idea of what to write.

To stop the server, press Ctrl-C in its terminal. It waits up to 10 seconds
for players to finish. Press Ctrl-C again to stop at once. The server reads a
file when it first needs it, so after you edit a file, stop the server and
start it again.

## 2. Add a room

Make a folder for your first area. An area is a group of rooms in one
folder under `game/domains/`. Make two files:

```lua
-- game/domains/town/square.lua
return room {
  name  = "Town Square",
  desc  = "A cobbled square. A {cyan}fountain{/} bubbles in the middle. A road leads north.",
  exits = { north = "market" },
}
```

```lua
-- game/domains/town/market.lua
return room {
  name  = "Market",
  desc  = "Stalls line a narrow street. The square is to the south.",
  exits = { south = "square" },
}
```

You do not write classes. The file says what the room is. An exit is the name
of another file in the same folder, without `.lua`.

Tell the game where players start. A setting goes in `game/config/`, in a
file with the name of the Lode setting it changes (`lode/defaults/world.lua`
here):

```lua
-- game/config/world.lua
return { start = "game/domains/town/square" }
```

Stop the server, start it, and log in. You arrive in your square.

## 3. Add an item

An item is a file too. `persist = true` keeps it where a player puts it
down, across a restart.

```lua
-- game/domains/town/items/lantern.lua
return item {
  name    = "brass lantern",
  ids     = { "lantern", "brass lantern" },
  desc    = "A small brass lantern. It is cold.",
  persist = true,
}
```

`ids` are the words a player may type to name it. Now put one in the square.
A room lists what it makes in `spawn`. Replace `square.lua`:

```lua
-- game/domains/town/square.lua
return room {
  name  = "Town Square",
  desc  = "A cobbled square. A {cyan}fountain{/} bubbles in the middle. A road leads north.",
  exits = { north = "market" },
  spawn = { { "game/domains/town/items/lantern", max = 1 } },
}
```

A spawn path starts at the lib folder, so it begins with `game/`. With
`max = 1`, the room makes a lantern again at each reset if none is there.

## 4. Add an NPC

```lua
-- game/domains/town/keeper.lua
return npc {
  name = "market keeper",
  ids  = { "keeper", "market keeper" },
  desc = "A tired keeper who counts coins.",
  talk = { "Mind the lantern light." },
}
```

`talk` lines are said when a player arrives. Add the keeper to the market.
Replace `market.lua`:

```lua
-- game/domains/town/market.lua
return room {
  name  = "Market",
  desc  = "Stalls line a narrow street. The square is to the south.",
  exits = { south = "square" },
  spawn = { { "game/domains/town/keeper", max = 1 } },
}
```

## 5. Add a command

A command is one file. The folder says who may run it: `players/` is for
everyone. The file name is the word the player types.

```lua
-- game/cmds/players/wave.lua
return command {
  aliases = { "smile" },
  run = function(self, who, rest)
    who:show("You wave.\n")
  end,
}
```

`run` is the only field you must give. `who` is the player. `rest` is the
text after the word. Every text you send to a player should be short and
plain, because a screen reader speaks it. `help commands` has the rest.

## 6. Change a setting

Lode has many settings. Each lives in `lode/defaults/<name>.lua`. To change
one, write a file with the same name in `game/config/`, with only the keys
you change:

```lua
-- game/config/accounts.lua
return { max_characters = 3 }
```

Players may now have three characters. `doc/lib/accounts.md` lists the keys.

## 7. Check the game

Stop the server first if you like. The check does not need it.

```
just check-game
```

You should see:

```
No problems found in 7 files (game/domains).
```

Now make a mistake on purpose. Change `max_characters` to `max_charcters` in
`game/config/accounts.lua` and run the check again:

```
game/config/accounts.lua: 'max_charcters' is not a setting here (did you mean 'max_characters'?).
1 problem found in 7 files (game/domains).
```

The check finds a misspelt field in a room, an exit to a file that is not
there, a command that cannot load, and more. The exit code is 1 when it finds
a problem, so you can run it in a script. `doc/lib/lint.md` has the list.

Fix the mistake, start the server, and play your game:

```
look
get lantern
north
wave
```

## Where to go next

- `doc/lib/objects.md`: every field of a room, an item and an NPC.
- `doc/lib/commands.md`: arguments, roles and permissions.
- `doc/lib/layout.md`: how your game extends Lode, and how to upgrade.
- `doc/lib/areas.md`, `doc/lib/species.md`, `doc/lib/slots.md`: areas,
  bodies and armour.
- `help builder` in the game lists every builder topic.
