# Your settings

`/pref` lists your settings. Each one has a name and a value, and the game's
default is shown next to it.

- `/pref`: list every setting.
- `/pref <name>`: show one.
- `/pref <name> <value>`: change one.
- `/pref reset <name>`: go back to the game's default.

Your choices are saved with your character.

## The settings

- `brief`: `on` or `off`. Moving shows only the room name and exits. `look`
  always shows the whole room. `/brief on|off` is a short way to set it.
- `prompt`: `on` or `off`. Send a prompt line after each command.
- `time`: `local`, `home` or `off`. Which clock `time` and `date` read
  (`help time`).
- `accuracy`: how exact `time` and `date` are (`help time`).
- `prompt_format`: the text of the prompt, up to 40 characters. Setting it
  turns the prompt on. `/prompt set <text>` is a short way to set it.

## Prompt fields

Put a field in braces in the prompt text and it fills in each time:

- `{name}`: your character's name.
- `{room}`: the name of the room you are in.
- `{role}`: your privilege level.

For example, `/pref prompt_format {room} >` shows `Market Square >`. Type `{{`
to get one `{` character. Games can add more fields.

## Screen readers

A prompt is sent as a prompt, not as text, so a screen reader is not told it
again with every line. If it is noisy, turn it off with `/prompt off`.

See also `help brief` and `help accessibility`.
