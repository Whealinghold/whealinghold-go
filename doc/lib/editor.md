# Editor support for Lua

Open `lib/` as a workspace folder in VS Code with the "Lua" extension (sumneko,
the standard Lua language server). `lib/.luarc.json` sets it up:

- Lua 5.1 with only the libraries the sandbox opens (base, string, table, math).
  `io`, `os`, `debug`, `package` and `coroutine` are off, so using them warns.
- `lib/stubs/efuns.lua` is a `---@meta` file with a typed declaration of every
  efun. You get autocomplete, hover docs and argument warnings for `send`,
  `call_out` and the rest, and no "undefined global" warning for them.

The driver never loads `lib/stubs/`.

## Keeping the stubs true

`doc/contracts/efuns.md` is the contract. When you add or change an efun:

1. Change the Go registration and the heading in `efuns.md`.
2. Change the matching `function name(args) end` in `lib/stubs/efuns.lua`.

`TestEfunStubs` (`driver/internal/vm/luart/stubs_test.go`) fails when the set of
registered efuns, the stubs and the `efuns.md` headings differ in name, or when
a stub and its heading differ in parameter names. Return types and
descriptions in the stubs are not checked.

## Checking the lib

    just lua-check

runs `TestLuaCheck` and `TestEfunStubs`. The first parses every `.lua` file under
`lib/` with the driver's own Lua parser (syntax errors fail) and rejects CRLF
line ends and trailing whitespace. It is not luacheck: it does not find unused
variables or undefined globals. The language server shows those while you edit.
