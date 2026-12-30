-- Safe use of llm_complete (doc/contracts/llm.md, doc/lib/llm.md).
--   load_object("lode/daemons/llm").ask{
--     model = "chat", purpose = "npc-dialogue", user = player_name,
--     system = "You are a gruff innkeeper.",   -- your text; may be nil
--     say = line,                              -- the player's text; always a `user` message
--     fallback = "He grunts.",                 -- shown on every failure
--   }, obj, "method")
-- Later obj:method(text, ok) runs. text is the model's reply already passed through
-- escape(), so it is safe to send. On any failure (off, busy, over budget, timeout...)
-- text is `fallback` and ok is false. A failed call never raises. The reply is
-- untrusted: never use it to decide a rule or a permission.
local LLM = {}

local function finish(job, text, ok)
  job.obj[job.method](job.obj, text, ok)
end

-- Called by the driver (or by call_out when the request itself was refused).
local function done(job, res, err)
  if err or not res or type(res.text) ~= "string" or res.text == "" then
    pcall(metric_count, "llm_replies", 1, "fallback")
    return finish(job, job.fallback, false)
  end
  pcall(metric_count, "llm_replies", 1, "ok")
  finish(job, escape(res.text), true)
end

function LLM.ask(opts, obj, method)
  local job = { obj = obj, method = method, fallback = opts.fallback or "" }
  job.done = done
  local messages = {}
  if opts.system then messages[#messages + 1] = { role = "system", content = tostring(opts.system) } end
  messages[#messages + 1] = { role = "user", content = tostring(opts.say or "") }
  local ok = pcall(llm_complete, {
    model = opts.model, purpose = opts.purpose, user = opts.user,
    max_tokens = opts.max_tokens, messages = messages,
  }, job, "done")
  if not ok then -- bad arguments: still never raise
    pcall(metric_count, "llm_replies", 1, "refused")
    call_out(obj, method, 0, job.fallback, false)
  end
end

return LLM
