# Connecting

This chapter shows you how to reach an NL-MOO world and leave it again: which program to connect with, how to log in as your player, how to make a player of your own where a world allows it, and what the messages you see along the way mean. It ends with a note on how to read the examples in the rest of this guide.

## What you need

An NL-MOO world is a program running on someone's computer, called the server, that many people connect to at once. Each person who connects plays as a **player**, a character in the world with a name and a password. The people who run the world are its **wizards**.

Before you can connect, you need three things from the world's wizard, or from wherever the world is announced:

- **The server's address**, such as `moo.example.net`, or `localhost` if the server runs on your own computer.
- **The port or ports to connect to.** An NL-MOO server takes telnet connections on port 8888 unless its wizard chose another, and SSH connections, if it offers them, on a port its wizard chose, often 2222.
- **A player name and password**, unless the world lets you make your own player (see "Making your own player", below).

## Choosing a program

You connect with a program on your own computer, called a client. Any of three kinds will do:

- **A telnet program.** Telnet is the oldest and simplest way in: the client sends what you type and shows what the server sends back. Most Linux systems have a `telnet` command, or can install one from their package manager, and Windows has one too (see "Telnet on Windows", below). Macs no longer come with one, so on a Mac a MUD client or SSH is easier. Telnet does not encrypt anything, including your password, so use it on a network you trust, or for a server on your own computer.
- **A MUD client**, such as Mudlet or TinTin++. These are programs made for text worlds like this one. They connect the same way a telnet program does, with the address and the telnet port, and add comforts such as a separate line for typing and a scrollback you can search. PuTTY also works, in its "Raw" or "Telnet" mode.
- **An SSH client.** SSH encrypts everything, including your password, so it is the safe way to connect over the internet. Windows 10 and later and macOS come with an `ssh` command, and so do most Linux systems. Not every world offers SSH; its wizard will tell you if yours does.

The world is the same whichever way you connect. Your player, the commands you type and what you see are all the same; only the way you log in differs.

## Connecting with telnet or a MUD client

Give the client the server's address and its telnet port. With the `telnet` command, that is:

```sh
telnet moo.example.net 8888
```

The server answers with its welcome message, called the login banner, and a line saying what you can type:

```text
Welcome to NL-MOO.
This server is free software under the GNU Affero General Public License,
version 3, and comes with ABSOLUTELY NO WARRANTY.
Its source code is at https://github.com/fpl9000/nl-moo

Type "connect <name> <password>" to connect, "help" for help, or "quit" to
leave.
```

The line about the source code may name a different address on your world, because a world that runs a changed copy of the server points to its own copy.

At this point you are connected to the server but not yet playing. Only four commands work here: `connect`, `create` (where the world allows it), `help` and `quit`. Anything else gets the same reminder of what you can type.

To log in, type `connect` followed by your player's name and your password. In this example, and throughout this guide, the line starting with `> ` is the one you type, without the `>`, and the rest is what the server prints; [How to read the examples in this guide](#how-to-read-the-examples-in-this-guide), at the end of this chapter, says more.

```text
> connect Ada <password>
*** Connected ***
first room
A plain room with a doorway to the north.
You see Wizard, a brass lamp, an oak chest and Bob here.
```

The name can be typed in any mix of capitals and small letters, but the password must be typed exactly. Once you are connected, the server shows you the room you are in, as if you had typed `look`; [Looking and moving around](03-looking-and-moving.md) explains what those lines mean. Everyone else in the room sees:

```text
Ada has connected.
```

If the name or the password is wrong, the server does not say which, so that nobody can find out a player's name by guessing:

```text
> connect Ada wrongpw
Either that player does not exist, or has a different password.
```

Leaving out the password gets a reminder of the form:

```text
> connect Ada
Usage: connect <name> <password>
```

### Telnet on Windows

Windows includes a telnet client, but it is an optional part of Windows that is turned off at first. If typing `telnet` gives an error, turn on the feature named Telnet Client in Windows' optional features, or use a MUD client or PuTTY instead.

Windows' telnet client may also not show what you type, because the server does not repeat your typing back to you. If that happens, start the client by typing `telnet` alone, with no address. At its `Microsoft Telnet>` prompt, type `set localecho` to have it show your typing, and then `open moo.example.net 8888` to connect. If you are already connected, Ctrl-] takes you to that prompt, where you can type `set localecho` and then press Enter on an empty line to go back to the world.

## Connecting with SSH

If your world offers SSH, connect with your player's name as the SSH user name, giving the SSH port with `-p`:

```sh
ssh -p 2222 ada@moo.example.net
```

The `ssh` program asks for your password; it is the same password that `connect` takes. The first time you connect, `ssh` also shows the server's key fingerprint, a string that starts with `SHA256:`, and asks whether to trust it. If your wizard has told you the fingerprint, check that the two match before you answer yes. `ssh` remembers the key, and it warns you if the key ever changes, which would mean that you may not be talking to the real server.

Over SSH you are logged in at once, without a `connect` line. The server shows its banner without the line about what to type, and then connects you:

```text
Welcome to NL-MOO.
This server is free software under the GNU Affero General Public License,
version 3, and comes with ABSOLUTELY NO WARRANTY.
Its source code is at https://github.com/fpl9000/nl-moo

*** Connected ***
first room
A plain room with a doorway to the north.
You see Wizard, a brass lamp, an oak chest and Bob here.
```

Typing over SSH works as it does in a terminal: the server shows what you type, and you can use backspace, the left and right arrows to edit the line, and the up arrow to bring back an earlier command. When something happens in the world while you are half way through typing a line, the server prints the news and then shows your half-typed line again below it, so nothing you typed is lost. Ctrl-C does nothing; to leave, type `quit` or press Ctrl-D on an empty line.

A new player cannot be made over SSH, because SSH settles who you are before the world sees your connection. To make your own player, connect with telnet first (see the next section).

## Making your own player

Most worlds have their wizards make players, and a wizard will give you your name and password. Some worlds also let newcomers make their own. On such a world, the line under the banner also mentions `create`:

```text
Type "connect <name> <password>" to connect, "create <name> <password>" to make
a new player, "help" for help, or "quit" to leave.
```

Type `create` with the name you want and a password, and the server makes the player and connects you as it:

```text
> create Zed <password>
*** Connected ***
first room
A plain room with a doorway to the north.
You see Wizard, a brass lamp, an oak chest, Ada and Bob here.
```

A name is one word of 2 to 20 letters, digits, `-` and `_`, and must not start with a digit. It must differ from every other player's name, ignoring capitals, and it cannot be `me` or `here`, which have special meanings in commands. A password is one word, with no spaces. If the server turns a name down, it says why:

```text
> create bob <password>
There is already a player named bob.
> create me <password>
"me" is a word the parser uses, so it cannot be a player's name.
> create 9lives <password>
A player's name may not start with a digit.
```

To stop one person making players in bulk, the server allows only a few new players from the same network address in an hour (one, unless the wizard changed it). After that, it replies:

```text
Too many players were made from your address in the last hour. Try again later.
```

On a world that does not let newcomers make players, `create` gets:

```text
You cannot create a player here. Ask a wizard to make one for you.
```

## Connecting again from somewhere else

You can be connected only once at a time. If you connect again while you are still connected, say from a laptop after leaving your desk, the new connection takes over. The old one reads this and is closed:

```text
Connected from elsewhere.
```

Nobody else is told anything, and you stay exactly where you were, because as far as the world is concerned you never left. Settings you made for the old connection with `@option` (see [Your character](02-your-character.md)) are not carried over, because they belong to a connection, not to your player.

## Leaving

Type `quit` to leave:

```text
> quit
*** Disconnected ***
```

When you leave, everyone in the room you were in sees:

```text
Ada has disconnected.
```

You are then sent home, which for a new player is the room where new players start, so that is where you will be when you next connect. Closing your client's window, or losing your network connection, has the same effect as `quit`, except that you do not see the goodbye.

While you are away, your player stays in the world, at home. That is why a room can list people who are not playing just then: in the examples in this guide, the first room often shows Wizard, the world's first wizard, who is not connected. The `who` command lists who is connected now (see [Talking with other players](05-talking.md)).

Anything that other players say or do while you are disconnected is not kept for you, so you will not see it when you come back.

If the server itself is stopped while you are connected, you see this before your connection closes:

```text
*** The server is shutting down. ***
```

## How to read the examples in this guide

The examples show what appears on your screen. A line that starts with `> ` is one you type, and the `>` is not part of it: in the example below you type `take lamp` and press Enter. Every other line is what the server prints.

```text
> take lamp
You take the brass lamp.
```

When an example shows what two players see, it uses two blocks, each introduced by a sentence that says whose screen it is. A line holding only `...` marks output left out.

The examples come from a small demonstration world, with a first room, a garden to its north, a brass lamp and an oak chest, and with players named Ada and Bob. Your world will have other rooms and other things in them, and what the server prints about them will differ, but the commands work the same way. Some replies show an object's number, such as `#18`; those numbers differ from world to world, so yours will not match.

The server wraps long lines to fit your window, or to 80 columns if your client does not say how wide its window is. The examples are wrapped at 80 columns, so on a wider or narrower window you will see the same words broken into lines differently.
