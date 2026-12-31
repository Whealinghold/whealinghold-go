# Staff commands

What each command needs is a permission of your role (`help role-config`).

- `/bugs [open|claimed|closed]`: list reports. `bug.manage`.
- `/bugs show|claim|release|comment|close|reopen <n>`: work on a report.
  `bug.manage`. `/bugs help` explains each.
- `/bugs forward`, `/bugs purge <n>`: forward or delete reports. `bug.admin`.
- `/reset <login or character>`: a temporary password for an account.
  `account.reset`.
- `/lock <name> [reason]` and `/unlock <name>`: lock or unlock an account.
  `account.lock`.
- `/promote <character> <role>`: set a character's role. `role.set`
  (see `help promote`).
- `/time`: show the clocks (`build`). `/time set|pause|resume <clock>`: change
  one. `time.set` (see `help calendar`).

`/reset` and `/lock` work only on accounts whose characters you outrank.
See `doc/lib/accounts.md` and `doc/lib/bugs.md`.
