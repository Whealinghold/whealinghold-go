-- SHIPPED box defaults. Do not edit: an upgrade replaces this file. Put your changes in
-- game/config/box.lua. Every key is optional. After an edit run update("game/config/box")
-- (or restart). A call to lode/util/box can still override any key. See doc/lib/box.md.
return {
  style = "single",   -- "single" | "double" | "ascii"
  width = 60,         -- most columns a box uses
  -- Border colour, or false for none (the client's own colour). Lode ships a blue to purple
  -- gradient; set `border = false` in game/config/box.lua for plain borders:
  --   "cyan", "c33", "#33aaff"             one colour (the 8 names, c0..c255, or #rrggbb)
  --   {"#ff5533", "#3355ff"}               a gradient across the box, left to right; two or more
  --                                        #rrggbb stops. Clients with fewer colours get the nearest.
  border = {"#3b82f6", "#a855f7"}, -- blue to purple
}
