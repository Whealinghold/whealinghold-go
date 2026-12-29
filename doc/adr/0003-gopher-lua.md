# ADR 0003: The lib runs on Lua, using gopher-lua

Status: accepted. Supersedes ADR 0001.

## Context

ADR 0001 chose our own language and VM, partly to learn how a VM works. We
dropped that goal. What remains:

1. **Hot reload.** Change lib code while players stay connected.
2. **Builders.** People can write lib code without the Go toolchain or access to
   the server, inside a sandbox.
3. **A playable game soon.** Learning Go is done through the driver, not through
   a language implementation.

Other options were rejected in ADR 0001 and in the discussion that led to it: a
lib in Go (no hot reload or builders), Yaegi (crashed on generics and
range-over-func in our spike, stdlib tables stop at Go 1.22), Starlark (frozen
globals, awkward for mutable objects), Wasm (heavy tooling), reusing the FluffOS
VM (not embeddable). Lua gives goals 1 to 3 at the lowest cost.

## Decision

- The lib is written in Lua, run by `github.com/yuin/gopher-lua` (Lua 5.1).
  Checked on GitHub: MIT license, v1.1.2 (April 2026), not archived.
- The runtime is a `vm.Runtime` implementation in `driver/internal/vm/luart`. The
  contract in `doc/driver/runtime.md` is unchanged, except that `vm.Factory` now
  returns an error, because loading a lib can fail. `vm/fake` stays as a test
  double.
- **Object model on top of Lua.** A *program* is a file that returns a class
  table. An *object* is a table whose metatable `__index` is its class.
  `inherit` is `setmetatable(Class, {__index = Parent})`. The driver provides
  `load_object` and `clone_object` efuns. Hot reload re-runs the file and
  updates the existing class table in place, so live objects see new methods.
- **Handles, not raw tables.** The lib passes object references around as
  handles the driver can invalidate, so `destruct` can make a reference stop
  working. Details to be decided in `doc/contracts/object-model.md`.
- **Sandbox.** Open only safe standard libraries (no `os`, `io`, `debug`,
  `package` loading from disk). The lib gets the efuns we register.
- **Execution limit.** Call `L.SetContext(ctx)` with a per-apply timeout.
  gopher-lua checks it before every instruction, so a runaway loop is stopped.
  It is a time limit, not an instruction count. Bound the stacks with
  `Options.CallStackSize` and `Options.RegistryMaxSize`.
  **Never use `SetMx`.** It calls `os.Exit(3)` when the whole process passes the
  limit.
- **Lua errors and panics** from an apply are recovered and returned as errors
  (runtime.md, rule 3).
- All Lua state is touched only from the game loop goroutine. An `LState` is not
  safe for concurrent use (architecture, rule 1).

## Consequences

- No language to design or maintain. `doc/lib/language.md` is not needed. Lib
  conventions go in `doc/lib/conventions.md`.
- Lua differs from LPC: arrays and mappings are both tables, indexes start at 1,
  no static types, and `destruct` semantics need the handle design above.
  Keep efun and apply names LPC-like so LPC knowledge carries over.
- gopher-lua is Lua 5.1 only. If we later need 5.4, `arnodel/golua` is an option
  (active, but pre-1.0). The `vm.Runtime` boundary keeps that swap local.
- gopher-lua has no heap limit. The driver bounds each apply instead: it watches
  heap growth and cancels the apply past `-memory` (see doc/driver/runtime.md).
  A second limit (`-heap`) caps the whole heap.
- A time limit via context needs the context to be created per apply. Measure
  its cost.
- If we ever want our own VM again, the Lua lib is the reference
  implementation. It means a deliberate port.
