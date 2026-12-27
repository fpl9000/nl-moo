# Contributing to NL-MOO

This file says how bugs in NL-MOO are tracked, and how to test the code that depends on a model without an API key. It applies to everyone who works on the repository, people and AI agents alike.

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

## Testing inference without an API key

Where no Anthropic API key is available, as in a cloud sandbox, the manual provider of design §14.5 stands in for the model: the server writes each prompt to a file and waits, with no timeout, for the answer in another file.

- **Live play:** `nl-moo serve -inference-provider manual <db>` (or `inference_provider = "manual"` in `nl-moo.toml`). Prompts appear as `req-0001.txt`, `req-0002.txt` and so on in `manual_inference_dir` (default `inference` beside the database), and the server's log names each one. Write each answer to `resp-NNNN.txt` with the same number, under another name first and then renamed, because the server reads the file as soon as it appears.
- **Recording a cassette:** delete the cassette, then run its test with `NLMOO_RECORD=1`, `NLMOO_MANUAL_DIR` set to an absolute directory, `-timeout 0`, and `-run` narrowed to one test (for a transcript, one mode, such as `TestTranscripts/brass-lamp/telnet`, since the three modes run at once). Prompts the cassette lacks go to that directory; the answers are saved with the model recorded as `manual:` and the configured model. A transcript usually fails at the first answer's prose; update the transcript's expected lines from the failure and run again, and the answers already saved are replayed.

**Answer honestly.** Each request is answered by a fresh model session (such as a new subagent) that is given the request file and told to read nothing else: not the code, the design, the test's expected output or earlier answers. An answer written by someone who knows what the code expects proves nothing. Even then, a pass shows that the prompt is clear to a capable model, not that the configured model copes with it, so a cassette made this way is re-recorded from the real models when a key is at hand.
