# Talking with other players

This chapter shows you how to talk with the other people in a world: speaking to everyone in a room, acting out what you do, whispering to one person beside you, and paging someone wherever they are. It also shows how to find out who is connected.

## Saying something

To speak to everyone in the room, type `say` and what you want to say:

```text
> say Hello, Bob.
You say, "Hello, Bob."
```

Everyone else in the room sees it with your name. Bob, in the same room, sees:

```text
Ada says, "Hello, Bob."
```

Because saying things is so common, a line that starts with a double quote mark is a `say` too, and needs no closing quote:

```text
> "Have you seen the garden?
You say, "Have you seen the garden?"
```

Your words are passed on exactly as you type them, capitals and punctuation included. Only the people in the same room hear you: someone in the next room hears nothing, however loudly you type. `say` on its own gets "Say what?".

## Acting

`emote` shows an action instead of speech. Whatever you type after it follows your name:

```text
> emote waves.
Ada waves.
```

Everyone in the room, you included, sees the same line. A line that starts with a colon is an `emote` too, so `:waves.` does the same. Start the action with a verb, written as you would after your name, such as `:grins.` or `:sits down by the fire.`

An emote only describes; it does not do anything. When Bob types:

```text
> emote opens the chest and peers inside.
Bob opens the chest and peers inside.
```

everyone sees that line, but the chest stays closed. To open it, Bob types `open chest` (see [Handling objects](04-handling-objects.md#containers)). `emote` on its own gets "Emote what?".

## Whispering

To say something that only one person in the room hears, type `whisper`, your words, `to` and the player:

```text
> whisper Meet me by the gate to Bob
You whisper, "Meet me by the gate" to Bob.
```

Bob sees:

```text
Ada whispers, "Meet me by the gate"
```

and nobody else in the room sees anything. The player must be in the same room as you; to reach someone elsewhere, page them instead (below).

`whisper` finds where your words end by looking for the first word that it treats as joining two parts of a command, and for a whisper that word must be `to`. So a whisper fails if its words contain one of those joining words before the `to` that names the player: a "to" of their own, or another such as "in", "on", "at", "with", "for", "about", "from", "is" or "as":

```text
> whisper The key is in the garden to Bob
I see no key here.
```

If your message needs one of those words, page it instead: a page is just as private, and it reaches someone standing beside you as well as someone far away.

Other replies from `whisper`:

- **"You can't whisper to yourself."** You named yourself.
- **"The brass lamp can't hear you."** You named something that is not a player.
- **"Whisper what?"** You gave a player but no words.

A whisper to a player in the room who is not connected is sent, but nobody reads it. `who`, below, shows who is connected.

## Paging

To send a message to one player wherever they are in the world, type `page`, the player's name and your message:

```text
> page Bob Come and see the garden.
You page Bob.
```

Ada has gone north into the garden, and Bob, still in the first room, sees:

```text
Ada pages, "Come and see the garden."
```

and nobody else sees anything. Unlike `whisper`, `page` takes the player's name first and everything after it as the message, so your message can contain any words at all.

A page reaches only a player who is connected. If they are not, nothing is sent and you are told so:

```text
> page Wizard hello
Wizard is not connected.
```

A name that belongs to no player gets "There is no player named Zed.", and a page with no message gets "Usage: page <player> <message>". The player's name can be typed in any mix of capitals and small letters.

## Who is connected

`who` lists the players who are connected now, with how long each has been connected and how long since each last typed something:

```text
> who
Player               Connected      Idle
Ada                  9 seconds      0 seconds
Bob                  8 seconds      4 seconds
2 players are connected.
```

A long idle time usually means that someone has stepped away from their keyboard, so they may not answer at once. `who` is also the way to tell who is really there, because, as [Connecting](01-connecting.md#leaving) explains, a room lists players who are not connected as well as those who are.
