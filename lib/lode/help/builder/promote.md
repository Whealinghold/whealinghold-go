# Changing roles

An admin or a site owner sets any character to any role with:

    /promote <character> <role>

The role is `player`, `moderator`, `wizard`, `arch wizard`, `admin` or
`site owner`. You can go up or down. Nobody can change their own role.

A character that is playing is disconnected, and gets the new role when it logs
in again. Each change is written to the audit log.

If a site has no owner, the server operator runs
`wheal operator grant <login> <character> site_owner`.

See `doc/lib/accounts.md`.
