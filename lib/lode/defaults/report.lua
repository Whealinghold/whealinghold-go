-- SHIPPED report defaults (lode/util/report.lua). Do not edit: an upgrade replaces this file. Put
-- your changes in game/config/report.lua (same keys; a key you set replaces the whole value here).
-- The numbers are a guess to test with real listeners (PRD question 16). See doc/lib/report.md.
return {
  words_per_second = 3,  -- the budget grows this many words for each second of the round (R65)
  floor_words = 12,      -- no report has a smaller budget; the report-length setting never scales it
  scale = { short = 0.5, normal = 1, long = 2 }, -- what the player's report_length multiplies the rate by
  hint = "",             -- words after "N more events." (for example "Say report."); off until that command exists
}
