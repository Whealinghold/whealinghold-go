-- SHIPPED mail defaults. Do not edit: an upgrade replaces this file. Put your changes in
-- game/config/mail.lua. Every key is optional: a missing or wrongly typed key
-- uses its default, so `return {}` works, and mail stays off. After an edit run
-- update("game/config/mail") (or restart). See doc/lib/mail.md for what each key does.
-- The URL and the token are never written here: they are named secrets the
-- operator stores for the driver (see doc/driver/http.md).
return {
  kind = "none",              -- "none" | "json" | "postmark" | "resend"
  url_secret = "mail_url",    -- secret that holds the whole endpoint URL
  auth_secret = "mail_token", -- secret that holds the API token (required for postmark and resend)
  from = "",                  -- sender address, for example "noreply@example.org"
  queue_max = 100,            -- messages waiting; send() refuses past this
  tries = 6,                  -- attempts before a message is dropped
  gap = 5,                    -- seconds between messages
  backoff = 30,               -- seconds before the first retry; it doubles, to one hour
  subject_max = 150,          -- bytes
  body_max = 4000,            -- bytes
  per_recipient = 3,          -- messages per recipient per rate_window
  rate_window = 3600,         -- seconds
  recipients_max = 2000,      -- recipients remembered for the rate limit
}
