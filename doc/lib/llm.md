# Using the LLM from lib code

`lode/daemons/llm.lua` is the safe way to call a model (contract: `contracts/llm.md`). It puts player
text in a `user` message, escapes the reply, and returns fixed text when anything fails, so
a builder cannot forget the rules.

```lua
local LLM = load_object("lode/daemons/llm")
LLM.ask({
  model = "chat", purpose = "npc-dialogue", user = player_name,
  system = "You are a gruff innkeeper. Answer in one sentence.",
  say = line,                      -- the player's words
  fallback = "The innkeeper grunts.",
}, self, "answered")

function Innkeeper:answered(text, ok)   -- text is safe to send; ok is false for the fallback
  send(self.id, text .. "\n")
end
```

Rules:

- The reply is untrusted. Do not use it to decide a rule, a price or a permission, and do
  not save it where other code trusts it. It is a player-visible line and nothing more.
- Put your own instructions in `system` and nothing the player wrote. A system prompt that
  holds player data can leak it to the provider.
- A call can fail at any time: the model is off, busy, over budget or slow. `fallback` is
  what the player sees then. Keep it short and in character.
- Use a `purpose` that names the feature. It shows in logs and metrics.
- The operator sets the aliases and limits (`doc/driver/llm.md`). The master may restrict
  which files may call with `valid_model(self, caller, kind, request)`.
- Calling `llm_complete` directly is allowed, but then you must `escape()` the text.
