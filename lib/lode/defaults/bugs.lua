-- SHIPPED bug report defaults. Do not edit: an upgrade replaces this file. Put your changes in
-- game/config/bugs.lua. Every key is optional: a missing or wrongly typed key
-- uses its default, so `return {}` works. After an edit run update("game/config/bugs")
-- (or restart). See doc/lib/bugs.md for what each key does.
return {
  text_max = 500,             -- bytes of report text
  comment_max = 500,          -- bytes per wizard comment
  resolution_text_max = 200,  -- bytes of the close note
  comments_max = 20,          -- comments per report
  errors_per_report = 5,      -- errors attached to a report
  error_msg_max = 256,        -- bytes kept of an error message
  page_size = 10,             -- reports per list page
  rate_limit = 3,             -- reports per rate_window, per character (wizards exempt)
  rate_window = 600,          -- seconds
  rate_account = 5,           -- reports per rate_window, per account
  max_open_each = 5,          -- open plus claimed reports per account (wizards exempt)
  max_open = 500,             -- open plus claimed reports; filing stops at the cap
  max_reports = 9000,         -- every report ever stored; keep under 10000
  error_ring = 50,            -- errors kept in memory
  auto_report = true,         -- lib_error may file reports
  auto_min_count = 1,         -- times an error repeats before it files
  auto_rate = 5,              -- automatic reports per auto_window
  auto_window = 600,
  auto_max_open = 50,         -- open automatic reports
  auto_reopen_after = 86400,  -- seconds before a closed error files again
  forward = {
    kind = "none",            -- "none" | "discord" | "json"
    url_secret = "bug_webhook",
    -- auth_secret = "bug_token",
    kinds = { "bug", "error" },
    names = false,            -- send the character name to the outside service
    max = 1500, tries = 6, gap = 15,
  },
}
