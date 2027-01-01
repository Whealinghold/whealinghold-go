# Wheal and Lode

Wheal and Lode are a toolkit for text games that many people play at once
over telnet (a MUD). They are made so that a game author writes little, and
so that a player who uses a screen reader can play what the author builds.

- **Wheal** is the driver. It is a program in Go (`driver/`). It runs the
  server, the network, the saved data and the Lua runtime. It does not know
  what your game is about.
- **Lode** is the standard lib. It is Lua code (`lib/lode/`). It gives you
  rooms, items, NPCs, commands, login, help, time, colour themes and more.
  You change it with settings and small files, not by editing it.
- **Your game** goes in `lib/game/`. An upgrade never touches it.

## Run it

You need Go and [`just`](https://github.com/casey/just).

```
just serve                # start the server on port 4000
telnet localhost 4000     # in a second terminal: type "new" to make an account
```

The first account you make owns the game. With an empty `lib/game/`, you land
in the small example game in `lib/lode/examples/start/`.

Other recipes:

```
just                      # list every recipe
just check-game           # check your rooms, items, NPCs, commands, settings
just lint                 # Go checks
go test -race ./...       # all tests (read doc/contributing.md first)
```

## Build a game

Start with [doc/lib/first-hour.md](doc/lib/first-hour.md). It takes about an
hour. You add two rooms, an item, an NPC and a command, change a setting, and
check the game. In a running game, type `help builder`.

A room is one short file:

```lua
-- lib/game/domains/town/square.lua
return room {
  name  = "Town Square",
  desc  = "A cobbled square. A {cyan}fountain{/} bubbles in the middle.",
  exits = { north = "market" },
}
```

## Read more

- [doc/documentation_index.md](doc/documentation_index.md): every document,
  and which one answers which question.
- [doc/lib/layout.md](doc/lib/layout.md): how your game extends Lode.
- [doc/contributing.md](doc/contributing.md): work on Wheal and Lode itself.
- [doc/roadmap.md](doc/roadmap.md): what is built and what is planned.
