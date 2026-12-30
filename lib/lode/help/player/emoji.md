# Emoji

In chat, type a name between colons and others see a small picture:
`:smile:` shows as a smiling face.

The names: smile, grin, laugh, wink, sad, cry, angry, surprised, thinking,
heart, thumbsup, thumbsdown, clap, wave, fire, star, sun, moon, rain, snow,
check, cross, warning, question, party.

A name that is not on the list stays as you typed it, with the colons.
A message shows at most 10 emoji. The rest stay as `:name:`.

## What you see

- Your client shows UTF-8: the emoji.
- It does not: two plain characters, such as `:)` for smile.
- Screen reader mode: the word, such as "smiling face". No picture and no
  symbols.

`/set emoji off` gives you the two plain characters even if your client shows
UTF-8. Screen reader mode still gets the word. The setting lasts until you
disconnect. Type `/set` to see it.

## Builders

Write `{emoji:name}` in text you own, and use `Emoji.expand` for player text.
See `help markup`.

Games use pictures only as extras. The words around them say the same thing.

See `help accessibility` and `doc/lib/emoji.md`.
