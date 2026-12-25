# NL-MOO user guide

The user guide is for players: people who connect to an NL-MOO world to explore it, talk with others, and build and program objects of their own. It assumes no experience of MOOs or other text worlds and no programming. People who run a world will want the [wizard guide](../wizard-guide/README.md) as well.

## Status

Chapters 1 to 5 are written, and describe the server as it stands at milestone M8: connecting, your character, looking and moving around, handling objects, and talking. Chapters 6 to 9 are still an outline. Design §18.6 asks for chapters to wait until the commands they describe have stopped changing, and the commands of chapters 6 to 9 are built or changed by milestones M9 to M15 of the [implementation plan](../../nl-moo-implementation-plan.md); chapters 1 to 5 describe commands that those milestones leave alone, apart from the additions noted under each chapter below, which will be added to the chapters when they are built. Until the rest is written, the repository's [README](../../README.md) and the in-game `help` command are the places to look. Each chapter below lists the design sections it draws on and the milestones that built, or will still change, what it describes. How the chapters are written is set out in [`conventions.md`](../conventions.md).

## Chapters

1. **[Connecting](01-connecting.md)**. Choosing a client (a telnet program, a MUD client or an SSH client) and connecting with each; making Windows' own telnet client show what you type; the login banner; `connect`, and `create` where a world allows strangers to make their own players; what "Connected from elsewhere." means; leaving with `quit`; and how to read the examples in this guide.
    - Design: §9.2 ("Accounts" and "Connections"), §13.4.
    - Milestones: built in M6 and M6b; M15 adds catching up on what happened while you were disconnected.
2. **[Your character](02-your-character.md)**. What the `@` at the start of some commands means; what a player name may be; changing your password with `@password`; setting your pronouns with `@pronouns`; describing yourself with `@describe me`; session settings such as `@option width=` and `@option colour=`; and finding help with `help` and `help <topic>`.
    - Design: §9.2, §9.3 ("Built-ins without `@`" and the four command methods).
    - Milestones: built in M6 and M7.
3. **[Looking and moving around](03-looking-and-moving.md)**. Reading a room with `look`; looking at people and things; walking through an exit by typing its name, such as `north` or `n`, or with `go`; and what you see when you arrive somewhere.
    - Design: §9.1 ("Exits"), §12.1, §10.
    - Milestones: built in M5 and M6; M12 lets rooms and objects react when someone arrives or leaves.
4. **[Handling objects](04-handling-objects.md)**. Carrying things with `take`, `drop` and `inventory`; giving things to other players; putting things into containers and taking them out again; and opening, closing, locking and unlocking containers.
    - Design: §12.1, §4.5 (the worked examples, for what the commands do), §9.1.
    - Milestones: built in M5 and M6.
5. **[Talking with other players](05-talking.md)**. Speaking to the room with `say` or `"`; acting with `emote` or `:`; whispering to someone in the same room with `whisper`; paging someone anywhere in the world with `page`; and seeing who is connected with `who`.
    - Design: §9.3 ("Built-ins without `@`"), §10.
    - Milestones: built in M6; M12 lets objects respond to what is said near them.
6. **How the server understands you** (`06-how-commands-are-understood.md`). How a typed line is matched to an object and an action; why "the lamp" and "lamp" mean the same thing; what "I see no lamp here." means and why a typo costs nothing; what happens when you are asked which of two things you meant; and how a line the server does not recognize is passed to an AI model, with the "(You meant: ...)" line that shows how it was read.
    - Design: §9.1.
    - Milestones: the exact-match part built in M6; M13 adds the AI model's reading of lines that do not match.
7. **Objects run by an AI model** (`07-objects-run-by-a-model.md`). Why some objects can do far more than the commands above; why they take a few seconds, and the line that appears at once while you wait; what it means when such an object does nothing or says it cannot act; and your daily allowance for these objects, and what happens when it runs out.
    - Design: §1, §7 (in outline only), §9.2 ("Latency needs narrating"), §12.5, §15.1.
    - Milestones: M9 runs the first such object; M10 adds daily allowances and second checks for careful objects; M11 and M12 let objects call one another and react to events.
8. **Building** (`08-building.md`). Your object quota and `@quota`; making things with `@create`; describing them with `@describe`; setting their properties with `@set`; making rooms and exits with `@dig`; who may change what, and `@perms`; changing an object's parent with `@chparent`; destroying objects with `@recycle`; and reading what others have built with `@show`, `@props` and `@methods`.
    - Note: nearly every command in this chapter starts with `@`, so the chapter should refer back to [Commands that start with `@`](02-your-character.md#commands-that-start-with-) in chapter 2 rather than explain the prefix again.
    - Design: §12.1, §12.2, §12.5, §4.1 to §4.4 (in outline), §9.3.
    - Milestones: built in M7; M12 adds rooms and objects that react to arrivals, departures and speech.
9. **Programming objects** (`09-programming.md`). Becoming a programmer; what a method is; writing a natural-language method in conversation with the Programmer using `@program`; what a contract is, in a builder's terms, and why the Programmer proposes one; care levels; trying a method safely with `@dryrun`; your building allowance; and removing methods and properties with `@rmmethod` and `@rmprop`.
    - Design: §11.1, §11.3, §12.2 to §12.5, §7.1, §7.2 and §7.5 (in outline), §9.3 ("Who may program").
    - Milestones: M10 adds `@dryrun` and care levels; M11 adds methods that call other methods; M14 adds the Programmer and conversational `@program`.

Chapters 8 and 9 come last so that, if they grow long, they can move into a separate builder guide together (see [`conventions.md`](../conventions.md#still-open)).
