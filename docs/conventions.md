# Conventions for the guides

This file sets out how the [user guide](user-guide/README.md) and the [wizard guide](wizard-guide/README.md) are written. It is for whoever writes or edits a chapter, not for the guides' readers. The guides themselves are planned in design §18.6, and their chapter outlines are each guide's README.

## Where files go

- **`docs/README.md`** is the index of the whole folder.
- **`docs/user-guide/`** holds the user guide, and **`docs/wizard-guide/`** holds the wizard guide. Each folder's `README.md` is that guide's contents page, which GitHub shows when the folder is opened. Today it is the guide's outline; as chapters are written, each line of the outline becomes a link to its chapter.
- **One file per chapter**, named with a two-digit number and a short lowercase slug joined by hyphens, such as `03-looking-and-moving.md`. The number fixes the reading order and makes GitHub and file managers list the chapters in that order. The outlines give each planned chapter's file name. If a chapter is added between two others, the later files are renumbered in the same pull request, and every link to them is updated.
- **Files stay flat within each guide's folder**, with no subfolders, so that a site generator can be added later without moving anything (see "Format", below).
- **No pictures for now.** Everything a player sees is text, so examples are text too. If a chapter ever needs an image, it goes in `docs/images/`, with alternative text that says what the image shows.
- **`docs/decisions.md`** stays where it is. It is developer material and is not part of either guide.

## Format

- **Plain GitHub-flavored Markdown**, readable as it stands on GitHub, in VS Code and in Obsidian, with no build step and no tools to install.
- **No hard wrapping.** Each paragraph, list item and table row is one long line, and the viewer wraps it. Hard-wrapped lines make every later edit reflow the paragraph and turn a one-word change into a large diff.
- **One `#` heading per file**, which is the chapter's title. Sections use `##` and subsections `###`; a chapter that seems to need a fourth level should probably be split.
- **Relative links** between files in this repository, such as `[Building](08-building.md)` or `[the README](../../README.md#creating-a-world)`, so that links work on GitHub, in a local clone, and in a site built from these files. Links to the design use its full GitHub address, with a section anchor where one helps.
- **Tables** only for lists of like things with two or three short columns, such as settings with their defaults. Explanations go in paragraphs.
- **Later publishing.** If the guides are ever wanted as a website, MkDocs or mdBook can build one from these same files: each needs only a small configuration file listing the chapters (`mkdocs.yml`, or mdBook's `SUMMARY.md`), and the numbered, flat layout above suits both. Neither is set up now, because GitHub already renders the files well.

## How examples are shown

### A player's session

A session is shown in a fenced code block marked `text`. A line the player types starts with `> `, and every other line is what the server prints, copied exactly:

```text
> look
first room
A plain room with a doorway to the north.
You see a brass lamp, an oak chest and Bob here.
> take lamp
You take the brass lamp.
```

Bob, in the same room, sees:

```text
Ada takes the brass lamp.
```

(Both blocks come from `testdata/sessions/first-world.txt`, with the players renamed.)

- **The `>` is not typed.** The first chapter of the user guide says so once, and later chapters rely on it.
- **One player's screen per block.** When a chapter shows what two players see, it uses two blocks, each introduced by a sentence naming whose screen it is, such as "Bob, in the same room, sees:".
- **Omitted output** is marked with a line holding only `...`.
- **Every transcript comes from the real server**, either from a run of the version the chapter describes or from a session transcript in `testdata/sessions/`, so that its wording is exactly the server's. Object numbers, which differ from world to world, are kept as the run printed them, and the chapter says once that a reader's numbers will differ.
- **Names in examples** are invented ones, such as Ada and Bob for players, never real people; a transcript taken from a run may have its players renamed, and nothing else in it changed. A password in an example is always written `<password>`.

### Shell commands

The wizard guide shows commands for the operating system's shell in fenced code blocks marked `sh` for Linux and `powershell` for Windows, giving both where they differ, as the repository's [README](../README.md) does. Commands are written without a prompt character, so that they can be copied and pasted as they stand. What a command prints, when it matters, goes in a separate block marked `text`.

### Commands and settings in prose

- **Anything a player or operator types** is set in inline code, such as `take lamp`, `@dig` or `nl-moo init`.
- **Placeholders** are lowercase words in angle brackets, written as the server's own usage messages write them, such as `connect <name> <password>` or `@dig <exit> to <room>`. Optional parts are in square brackets, such as `@make-player <name> [<password>]`. Alternatives are spelled out in words or shown as separate commands, such as "`@option colour=on` or `@option colour=off`", and not joined with `|`, because `|` is something a player really types in `@dig north,n|south,s to Kitchen`. (The design writes placeholders in capitals; the guides follow the server instead.)
- **What the server prints** is quoted in double quotes and copied exactly, such as "I see no lamp here."
- **Keys** are written in plain text, such as Ctrl-C, Ctrl-D and the up arrow.
- **Settings in `nl-moo.toml`** are set in inline code, with their default the first time a chapter mentions them, such as `open_registration` (off by default).
- **Objects** are named in words, with their number in inline code the first time a chapter mentions them, such as "the first wizard (`#2`)". The core objects' `$` names, such as `$player`, appear only where a reader has to type them.

## Audience and tone

### Both guides

- **Task first.** A chapter is organized around what the reader wants to do, not around the commands in alphabetical order or the server's internals. Each chapter opens with a sentence or two on what the reader will be able to do by the end of it.
- **The reader is "you".** Both guides address their reader directly, in plain, friendly prose and short paragraphs.
- **Standing alone.** A chapter must make sense without the design. It may link to a design section for readers who want to know why something works as it does, but nothing a reader needs in order to act may live only in the design.
- **Spelling** is American English, except where the server spells a name otherwise, such as `@option colour=`.
- **Terms** are explained the first time a chapter uses them, because readers often arrive at a chapter from a search rather than reading from the start.

### The user guide

The user guide is for players, including builders and programmers. It assumes that the reader can run a terminal program and type commands, and it assumes no experience of MOOs or other text worlds and no programming.

- **Player before builder.** The early chapters speak of commands, objects and rooms only. The word "method" first appears in the building chapter, and contracts, care levels and other machinery appear only in the programming chapter, and only as far as a builder needs them.
- **The model, in plain words.** The user guide says that some objects are run by an AI model, which is why they can take a few seconds and why they can say no when a budget runs out. It does not say "inference", "effects document" or "validator".
- **Building and programming come last** in the guide, so that if they grow long they can move into a separate builder guide as a unit (see "Still open", below).

### The wizard guide

The wizard guide is for the people who install and run a world. It assumes that the reader is comfortable with a command line and with editing a text file, and it assumes no knowledge of Go.

- **Consequences first.** Wherever a setting or command costs money or affects security, the guide says so plainly where the reader meets it, not only in the chapter on security or cost.
- **Terms of the trade.** The wizard guide may use "inference", meaning one request to a model, because every budget is counted in inferences and every bill depends on them. It defines the word in the models chapter and uses it consistently after that.

## The guides and the in-game `help`

This is the starting answer to the first open point of design §18.6.

- **The guides teach tasks; `help` is the reference for single commands.** A chapter shows a reader how to do something, using the commands it needs, and points to `help <topic>` for a command's details. The guides do not copy the full syntax of every command, so that there is little for the two to disagree about.
- **Nothing is generated.** Neither the guides nor the help text are produced from the other. The two are written separately and kept consistent by hand.
- **Keeping them in step.** Once a chapter exists, a pull request that changes the behavior or wording it describes updates the chapter in the same pull request. Because every transcript quotes the server exactly, searching `docs/` for a changed message finds the chapters to update.
- **Revisiting.** If the guides and `help` drift apart in practice, generating one from the other can be reconsidered then.

## Still open

The other two open points of design §18.6 are not settled by these conventions.

- **The Guide agent.** The Guide (`#13`, design §11.2) is meant to teach newcomers inside the world. How the written user guide and the Guide divide the work, and whether the Guide draws on the written guide, is still to be decided.
- **A builder guide.** A separate guide for builders, between the user guide and the wizard guide, may be worth having if the user guide's building and programming chapters grow long. The user guide is arranged so that those chapters can move out together.
