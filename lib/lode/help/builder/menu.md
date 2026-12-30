# Asking the player to pick

`Menu.pick` shows a numbered list and takes the player's next line as the
choice:

    local Menu = load_object("lode/util/menu")
    Menu.pick(player, {
      title = "Choose",
      options = {
        {key = "red", label = "Red", value = 1},
        {key = "blue", label = "Blue", value = 2},
      },
    }, self, "chosen")

    function Thing:chosen(player, option, line)
      if not option then return end  -- they cancelled
      player:tell("You chose " .. escape(option.key) .. ".\n")
    end

- The player types a number, a key, or the start of a key. `?` shows the list
  again. `q` cancels.
- A wrong answer asks again.
- `/quit` always works.
- For any other question, use `Modal.push` (`lode/util/modal.lua`). Its handler
  returns `true` to keep asking.

See `doc/lib/modal.md`.
