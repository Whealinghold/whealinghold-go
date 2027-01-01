# /choose

In a fight you choose what you do in each round. You can choose at any time.
What you chose happens when the round ends.

- `/choose shoot`: choose to shoot. The game decides which words it knows.
- Each choice is answered with one short line: "You will shoot this round."
- Choose again before the round ends to change it. The answer starts "You
  change your choice."
- If a choice cannot be made, the answer says why, and your earlier choice
  stays.
- If you choose nothing, you hold position.

Outside a fight, `/choose` says "You are not in a fight." Nothing here counts
down a timer. It is a slash command so that a chat line starting with "choose"
stays chat.

See `doc/lib/encounter.md`.
