-- SHIPPED slot defaults. Do not edit: an upgrade replaces this file. Put your changes in
-- game/config/slots.lua. Every key is optional. After an edit run update("game/config/slots")
-- (or restart). A game key replaces the whole value, so a game that adds a kind gives the full
-- list. See doc/lib/slots.md.
return {
  -- Body part kinds: opaque strings. Add `implant`, `socket`, `antenna`, ... for your genre.
  kinds = {"head", "face", "eye", "ear", "horn", "neck", "torso", "back", "shoulder", "waist",
    "wing", "tail", "arm", "wrist", "hand", "finger", "leg", "foot", "grip"},
  layers = {"under", "base", "outer"}, -- innermost first; replace for your genre
  default_layer = "base",              -- the layer a `covers` entry gets with no @layer
  default_species = nil,               -- species name for a living with none set (nil: none)
}
