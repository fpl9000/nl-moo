# Contributing to NL-MOO

This file says how bugs in NL-MOO are tracked. It applies to everyone who works on the repository, people and AI agents alike.

## Issues are for bugs

Bugs are tracked as [GitHub issues](https://github.com/fpl9000/nl-moo/issues), so that none is lost in a pull request comment or a chat, and so that the list of open and closed issues shows over time how stable the server is.

For now, issues are for bugs only: something in the server, its documentation or its CI that does the wrong thing, and checks that are still to be run and could turn one up, such as a set of instructions that nobody has yet tried. Ideas for new features don't go in issues. They go in the design's list of future enhancements, §18 of [`llm-moo-design-v2.md`](https://github.com/fpl9000/ai-docs/blob/main/llm-moo-design-v2.md) in the `fpl9000/ai-docs` repository, so that the design stays the one place where planned work is described.

## Reporting a bug

Open a new issue and choose **Bug report**. The form asks for the steps to reproduce the bug, what you expected and what happened instead, the line that `nl-moo -version` prints (or the commit you built from), and the operating system. Someone opening an issue through the GitHub API, as an AI agent does, doesn't see the form, so they give the same five things in the issue's text. Don't paste passwords or API keys; write `<password>` in their place.

Anyone who finds a bug while working on something else, including an AI agent working on another change, opens an issue for it instead of only mentioning it in a pull request or a chat, and then goes on with their own change. One issue covers one bug.

## Labels

Each issue gets one or more of these labels:

- **`bug`**: the server does something wrong, such as a command, the stored world, or the telnet or SSH side. The bug report form adds this label.
- **`docs`**: the problem is in the documentation, such as the README, a guide under `docs/` or the implementation plan: something that's wrong, missing, or not yet tried.
- **`ci`**: the problem is in continuous integration (`.github/workflows/ci.yml`) or in the builds and releases it makes.
- **`needs-laptop`**: only the maintainer can check it, on their own computer, because it needs something a cloud sandbox doesn't have, such as a Windows desktop with its own telnet client, or a real API key for a model.

GitHub's own labels, such as `duplicate` and `wontfix`, may be added when an issue is closed without a fix.

## Fixing a bug

A pull request that fixes a bug says `Fixes #N` in its description, where `N` is the issue's number, so that merging the pull request into `main` closes the issue and links the two. A pull request that fixes several bugs names each one, as in `Fixes #3, fixes #5`. If a pull request only helps with a bug without fixing it, it says `Refs #N` instead, which links the two without closing the issue.
