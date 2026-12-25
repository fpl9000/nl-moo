# Your character

This chapter is about your player: its name, its password, the pronouns the world uses for you, and the description other people read when they look at you. It also covers the settings of your connection, such as how wide the server wraps its lines, and how to find help without leaving the world.

## Commands that start with `@`

Many of the commands in this chapter start with `@`, such as `@password`, `@describe` and `@option`. The `@` is part of the command, so you type it. It marks a command that works on the world from outside the story: looking after your account and your connection, building things, programming them, reading what other people have built, and deciding who may change what. Commands without it are things your character does inside the story, such as `look`, `take`, `go`, `say` and `page`, along with `who`, `help` and `quit`. Most MOOs follow the same convention, so it will serve you in other worlds too.

The thing a command acts on can be part of the world either way. `take lamp` and `@describe lamp as A shiny lamp.` both act on the same brass lamp, but taking it is something your character does, which other people in the room see happen, while describing it, which only the lamp's owner may do, changes what the lamp is, from outside the story.

## Your name

Your player's name is how everyone else in the world sees you and how they reach you: it is what they type to give you something, whisper to you or page you. A name is one word of 2 to 20 letters, digits, `-` and `_`, and must not start with a digit. It must differ from every other player's name and other names, ignoring capitals, so `Ada` and `ada` cannot both exist. Two words have special meanings in commands and cannot be names: `me`, which always means yourself, and `here`, which always means the room you are in.

The name is set when your player is made, either by a wizard or by you with `create` (see [Connecting](01-connecting.md#making-your-own-player)). Only a wizard can change your name, so choose a name you will be happy to keep. If you do need a new one, ask a wizard, and the same rules apply to the new name. Trying it yourself gets:

```text
> @set me.name to "Ada2"
Only a wizard may change a player's name.
```

Your player is also an object in the world, with a number of its own. `examine me` shows it:

```text
> examine me
Ada (#20), owned by Ada.
Contents: nothing.
```

"owned by Ada" means that you own yourself: you may change your own description and pronouns, as this chapter shows, though not your name. "Contents" lists what you are carrying; [Handling objects](04-handling-objects.md) is about picking things up.

## Your password

To change your password, type `@password` followed by your current password and the new one:

```text
> @password <password> <new password>
Your password is changed.
```

A password is one word, with no spaces, and capitals matter. Asking for your current password first means that nobody can change it from a connection you left open. If the current password is wrong, nothing changes:

```text
> @password wrongpw <new password>
That is not your current password. Nothing was changed.
```

The new password works from your next login, over telnet and over SSH alike.

If you forget your password, ask a wizard. A wizard can give you a new one, which you can then change to one of your own with `@password`.

## Your pronouns

Objects in the world can refer to you by pronoun, as in "she picks up the lamp", rather than repeating your name. `@pronouns` sets the ones they use. Five common sets have short names:

```text
> @pronouns she/her
Your pronouns are now she/her/her/hers/herself.
```

The short names are `he/him`, `she/her`, `they/them`, `it/its` and `e/em`. Each of them sets all five forms: the one used as a subject ("she"), as an object ("her"), before a noun ("her lamp"), on its own ("hers") and the reflexive ("herself"), which the reply lists in that order.

For any other set, give all five forms, in that order, separated by `/`:

```text
> @pronouns ze/hir/hir/hirs/hirself
Your pronouns are now ze/hir/hir/hirs/hirself.
```

A set of five forms always takes the verb forms of "he" and "she" ("ze takes the lamp"). Anything other than a short name or five forms gets a reminder:

```text
> @pronouns xe/xem
Usage: @pronouns <set>, where the set is he/him, she/her, they/them, it/its,
e/em, or five forms such as xe/xem/xyr/xyrs/xemself.
```

Until you set your pronouns, the world uses they/them for you.

The commands described in this guide name you rather than using a pronoun, as in "Ada takes the brass lamp.", so you will not see much difference at first. Your pronouns matter for the things that players build, whose messages can use them.

## Describing yourself

When someone looks at you, they see your description. A new player has none, so at first another player sees:

```text
> look Ada
You see nothing special about Ada.
```

To describe yourself, type `@describe me as` followed by the description:

```text
> @describe me as A tall woman in a green coat, with ink on her fingers.
You describe Ada.
```

Everything after `as` is kept exactly as you typed it, so start it with a capital and end it with a full stop if you want it to read as a sentence. Now Bob, looking at Ada, sees:

```text
> look Ada
A tall woman in a green coat, with ink on her fingers.
```

To change your description, describe yourself again; the new description replaces the old one. You may describe only what you own, which at first means only yourself, so describing something else gets a refusal such as:

```text
> @describe lamp as A shiny lamp.
You may not change the description of the brass lamp.
```

The [building chapter](README.md#chapters) of this guide is about making things of your own.

## Settings for your connection

`@option` shows and changes settings that belong to your connection rather than to your player. They last until you disconnect, and they do not follow you to another connection. With nothing after it, `@option` shows the current settings:

```text
> @option
width=not set (the client's window, or 80) (now 80)
colour=off
```

**Width.** The server breaks long lines so that each fits your window. Many clients tell the server how wide their window is, and then lines are wrapped to that width, following the window as you resize it; a client that does not say gets 80 columns. To choose a width yourself, give a number of columns from 20 to 1000:

```text
> @option width=50
Lines are now wrapped at 50 columns.
> look
first room
A plain room with a doorway to the north.
You see Wizard, a brass lamp, an oak chest and Bob
here.
```

A width you set this way wins over your window's width until you disconnect. `@option width=80` puts it back to 80 columns; to have lines follow your window's width again, disconnect and connect again.

**Colour.** `@option colour=on` and `@option colour=off` turn colour on and off. The server does not use colour yet, so this changes nothing you can see for now. `color` works as well as `colour`.

## Finding help

`help` on its own lists the topics, grouped by what they are for:

```text
> help
Help topics. Type "help <topic>" to read one.

Getting around:   look, examine, go, inventory, help, who, quit
Things:           take, drop, give, put, remove, open, close, lock, unlock
Talking:          say, emote, whisper, page
Your connection:  connect, create, @option, @password
...
```

`help` followed by a topic shows a short description of that command, with its form:

```text
> help @password
@password <old password> <new password>

Changes your password. A password is one word, without spaces.
```

Most topics also answer to other words for the same command, so `help pronouns` and `help @pronouns` show the same text, and so do `help get` and `help take`. A topic that does not exist gets:

```text
> help dance
There is no help on "dance". Type "help" for the list of topics.
```

`help` works at the login prompt too, before you have connected. This guide explains how to do things; `help` is the quick way to check how a single command is typed.
