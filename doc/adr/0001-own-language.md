# ADR 0001: The lib runs on our own LPC-like language and VM

Status: superseded by ADR 0003 (Lua with gopher-lua). Kept for the alternatives
analysis. Reaffirmed 2026-12-29, then dropped the "learn how a VM works" goal.

## Context

We want the driver/lib separation that LPC drivers such as FluffOS have. The
lib is a separate body of code that the driver loads and runs at runtime.

Goals that decide this:

1. **Learn how a VM works.** Compiler, bytecode, stack machine, execution limit.
2. **Hot reload.** Change lib code while players stay connected.
3. **Builders.** People can write lib code without the Go toolchain or access to
   the server, with a sandbox around them.

## Alternatives considered

| Option | Why not |
|---|---|
| Lib in Go, compiled in | Simplest, but no hot reload, no builders, no sandbox. Right choice only if goals 2 and 3 do not matter. |
| Embed Lua or JS (`gopher-lua`, `goja`) | Gives 2 and 3, but not goal 1, and we would port the lib later if we wrote our own. |
| Yaegi (Go interpreter) | Attractive (lib in Go syntax, hot reload). Spike on Go 1.27.5: basics and context cancellation work, but it crashed on generics and range-over-func, and its stdlib tables stop at Go 1.22. Not goal 1 either. |
| Tengo, Starlark, Risor, Wasm (wazero) | Embeddable and viable for goals 2 and 3, but we would not learn how a VM works. Tengo is actively maintained and MIT licensed, so we keep it as a reference. |
| Reuse the FluffOS VM | It is an executable with global state, not a library. It would need cgo and would replace the driver instead of serving it. |

## Decision

- The lib is written in our own LPC-like language, run by a VM we write in Go.
- Pipeline: lexer, parser (AST), compiler, bytecode, stack-based VM. We do not
  build a tree-walking interpreter first. Goal 1 is the point, and a bytecode VM
  is also where the execution limit (an instruction counter) belongs.
- Keep a program/object split like LPC: a compiled program is shared, objects
  are instances with their own variables. This is what makes hot reload possible.
- We grow the language in small steps. The first version compiles and runs a
  minimal subset, just enough to run a master object that accepts a connection
  and echoes a line. Each later step adds only what the lib needs next
  (functions, variables, strings, arrays, mappings, inheritance).
- The driver/lib contract (efuns and applies) is defined by `vm.Runtime` and
  `vm.Host` (`doc/driver/runtime.md`).
- Nothing outside `driver/internal/vm/` may know how the VM works.
- References, not dependencies: FluffOS (design: program/object split,
  inheritance merged at compile time, eval cost) and Tengo (a compact Go
  compiler and VM). Copy ideas, not code.

## Consequences

- The driver is not playable with a real lib until the VM runs a minimal one.
  Until then `vm/fake` (a chat room in Go) keeps the driver runnable and
  testable. The first milestone must stay small to shorten that gap.
- We design the language ourselves. Keep it close to LPC where that is cheap, so
  LPC knowledge and examples still apply. Write deviations down in
  `doc/lib/language.md`.
- We own the execution limit (architecture rule 6) and build it into the VM loop
  from the start.
- Language bugs and lib bugs will be mixed together at first. Keep a test suite
  of small lib snippets with expected output.
- This is the most expensive option. If the language work stalls the project, a
  Go lib behind `vm.Runtime` or an embedded engine remains possible, because the
  interface does not change.
