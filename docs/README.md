# NL-MOO documentation

This folder holds the written documentation for NL-MOO. The two guides are for the people who use a world; the decision log is for the people who build the server.

## The guides

- **[User guide](user-guide/README.md)**: for players: connecting, moving around, handling objects, talking to other players, and building and programming objects of your own.
- **[Wizard guide](wizard-guide/README.md)**: for the people who run a world: installing the server, creating a world, configuring it, setting up the AI models and keeping their cost in hand, managing players, backups, and security.

Each guide's README is its contents page and outline: the chapters it has or will have, what each covers, and which parts of the design and which milestones each depends on. Design §18.6 asks for a chapter to be written only once the commands it describes have stopped changing. The first five chapters of the user guide, on connecting, your character, looking and moving around, handling objects, and talking, describe commands that milestones M9 to M15 of the [implementation plan](../nl-moo-implementation-plan.md) leave alone, and are written. The rest of the user guide, and all of the wizard guide, wait for those milestones; until then, the repository's [README](../README.md) and the in-game `help` command cover what they will.

## Developer material

- **[`decisions.md`](decisions.md)** is the running log of decisions made while building the server. It is written for developers and is not part of either guide.
- The design itself is [`llm-moo-design-v2.md`](https://github.com/fpl9000/ai-docs/blob/main/llm-moo-design-v2.md) in the `fpl9000/ai-docs` repository. The guides draw on it but must make sense without it.

## Writing the guides

[`conventions.md`](conventions.md) sets out how the guides are written: where files go and what they are named, the Markdown format, how examples and commands are shown, the audience and tone of each guide, and how the guides divide the work with the in-game `help`.
