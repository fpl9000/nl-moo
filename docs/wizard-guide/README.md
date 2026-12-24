# NL-MOO wizard guide

The wizard guide is for the people who run an NL-MOO world: installing the server, creating and configuring a world, setting up the AI models and keeping their cost in hand, managing players, keeping backups, and keeping the world safe. It assumes that you are comfortable with a command line and with editing a text file, and it assumes no knowledge of Go. Playing and building are covered in the [user guide](../user-guide/README.md).

## Status

This is an outline. The chapters are not written yet, because design §18.6 asks for them to wait until the commands they describe have stopped changing, which means after milestones M9 to M15 of the [implementation plan](../../nl-moo-implementation-plan.md). Until then, the repository's [README](../../README.md) covers downloading, building, creating a world, configuring it and connecting. Each chapter below lists the design sections it draws on and the milestones that built, or will still change, what it describes, so that it is clear when each can be written. How the chapters are written is set out in [`conventions.md`](../conventions.md).

## Chapters

1. **Getting the server** (`01-getting-the-server.md`). Downloading a tagged release or the newest `latest` build, and checking it against `SHA256SUMS`; building from source with Go instead; the Windows and Linux executables and the one-time `chmod +x` on Linux; and what `nl-moo -version` reports.
    - Design: §14.1. Also the repository's [README](../../README.md#downloading-a-build).
    - Milestones: built in M0, with release builds added after M4.
2. **Creating a world** (`02-creating-a-world.md`). Making a world database with `nl-moo init`, and the small demonstration world of `nl-moo init -demo`; the starting objects `#0` to `#14` and what each is for; setting the first wizard's password; and looking inside a world with `nl-moo dump`.
    - Design: §12.1, §5.
    - Milestones: built in M3, with `-demo` added in M6.
3. **Running and configuring the server** (`03-running-and-configuring.md`). Starting the world with `nl-moo serve` and stopping it cleanly; where `nl-moo.toml` lives and why an unknown key stops the server; the telnet and SSH listeners and the addresses they listen on; open registration and its rate limit; the login banner and the link to the server's source; and the server's log.
    - Design: §14.4, §9.2 ("Accounts" and "Connections"), §18.5.
    - Milestones: built in M6 and M6b; each later milestone adds the settings it needs.
4. **AI models and what they cost** (`04-models-and-costs.md`). What an inference is; setting the API key through the environment variable that `api_key_env` names, and why the key never goes in `nl-moo.toml`; running a world without any model (`mechanical_only`); choosing a model for each care level under `[models]`; limiting concurrent requests with `max_concurrent_inferences`; checking the setup with `nl-moo interp-smoke`; and what a busy world is likely to cost.
    - Design: §15, §7.5, §12.5, §14.4.
    - Milestones: built in M8; M9 to M13 add the features that spend inferences, and M15 adds `@usage` cost reports.
5. **Players and wizards** (`05-players-and-wizards.md`). Making players with `@make-player`; granting and removing wizard and programmer status with `@wizard`, `@unwizard`, `@programmer` and `@unprogrammer`; resetting a password with `@newpassword`; renaming a player, which only a wizard may do, with `@set #<number>.name to "<new name>"` and `@set #<number>.aliases to [...]`, under the same name rules as a new player; letting strangers make their own players, and the zero budget they start with; and why every new player is a claim on your bill.
    - Design: §9.2 ("Accounts"), §9.3, §4.1, §4.4 ("Players' names"), §12.5.
    - Milestones: built in M6 and M7; M10 adds the budget that self-registered players start with.
6. **Quotas, budgets and usage** (`06-quotas-and-budgets.md`). Object quotas and `@quota`; daily inference budgets for players, for building and for the world, and `@budget`; the limits on how often objects may react to events in a busy room; and reading spending with `@usage`.
    - Design: §12.5, §8.5, §9.3 ("Arguments of the other built-ins"), §15.2.
    - Milestones: quotas built in M7; M10 adds budgets and `@budget`; M12 adds the limits on reacting objects; M15 adds `@usage`.
7. **Wizard powers** (`07-wizard-powers.md`). What a wizard may do that others may not, and why to grant it sparingly; installing a method directly with `@program/raw`; changing an object's owner with `@chown`; freezing and unfreezing objects with `@freeze` and `@unfreeze`; and how changes to wizard and programmer status are recorded.
    - Design: §4.4, §4.5, §9.3, §10 ("Event scope").
    - Milestones: built in M7; the record of status changes was built with the account commands in M6.
8. **Backups and upkeep** (`08-backups-and-upkeep.md`). What is in the world database and which files must be kept with it, such as the SSH host key; nightly backups and restoring from one; how long the execution log is kept; and keeping the server running unattended.
    - Design: §5, §15.5, §9.2 ("Connections").
    - Milestones: M15 adds nightly backups and log retention.
9. **Security** (`09-security.md`). Why players on a network should connect over SSH rather than telnet; publishing the SSH host key's fingerprint; choosing listen addresses; the risks of open registration; why text written by players is never trusted, even by the AI model; keeping the API key safe; and the AGPLv3's requirement to offer your players the source of a modified server.
    - Design: §13, §9.2 ("Connections"), §18.5. Also [`LICENSE`](../../LICENSE).
    - Milestones: built in M6b; M15 hardens the server for unattended running.
