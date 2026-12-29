return item {
  name    = "brass key",
  ids     = { "key", "brass key" },
  desc    = "A small brass key, worn smooth.",
  weight  = 1,
  -- persist keeps a key that a player put down on the floor, or carries, across a restart.
  -- A key that the room spawned is never saved: the next reset makes it again.
  persist = true,
}
