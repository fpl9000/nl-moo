# Looking and moving around

This chapter shows you how to find your way around a world: how to read a room, how to look at the people and things in it, and how to walk from one room to the next.

## Reading a room

Everything in a world is somewhere, and for you that is usually a room. Type `look`, or just `l`, to see the room you are in:

```text
> look
first room
A plain room with a doorway to the north.
You see Wizard, a brass lamp, an oak chest and Bob here.
```

A room shows itself in three parts:

1. **Its name**, on the first line.
2. **Its description**, which says what the place is like. A room whose builder wrote no description leaves this line out.
3. **What is in it**, on the line that starts "You see": the people and things in the room, apart from you. A room with nothing else in it shows "You see nothing here."

People appear in that list even when they are not connected, because a player who leaves stays in the world (see [Connecting](01-connecting.md#leaving)). Here, Wizard and Bob are players, and the brass lamp and the oak chest are things.

The list does not include the room's exits, the ways out. A room's description is where you find them: this room's "doorway to the north" means that you can go north. If a description leaves you unsure, `examine here` lists the room's exits on a line of their own (see [Examining](#examining)).

You see the room the same way each time you arrive somewhere, and when you connect, so you need to type `look` only to see it again, for example after a long conversation has scrolled it away.

## Looking at people and things

To look at one person or thing, put its name after `look`:

```text
> look lamp
A dented brass lamp.
```

You see its description. Someone or something with no description gets:

```text
> look Bob
You see nothing special about Bob.
```

`look me` shows your own description, which is what others see when they look at you; [Your character](02-your-character.md#describing-yourself) shows how to write it.

You can type `look at lamp` too, if that comes more naturally.

### Naming things

You can name a thing by its full name, such as `brass lamp`, by one of its other names, which its builder chose (the lamp also answers to `lamp`), or by the start of either. So `look lamp`, `look brass` and `look brass lamp` all reach the brass lamp. Capitals do not matter, and a leading "the", "a" or "an" is ignored, so `look the lamp` works too.

A command can reach only what is near you: you, the room you are in, the people and things in that room, and what you are carrying. A name that matches nothing near you gets:

```text
> look sword
I see no sword here.
```

Things inside a container, such as a chest, are not near you in this sense until you take them out; [Handling objects](04-handling-objects.md#containers) explains how.

### Examining

`examine`, or `exam`, tells you a little more than `look`:

```text
> examine lamp
brass lamp (#18), owned by Wizard.
A dented brass lamp.
Contents: nothing.
```

The first line gives the thing's name, its number in the world and the player who owns it, usually whoever made it. Then come its description, if it has one, and what is inside it. Every object in a world has a number like `#18`, which never changes and is never given to anything else, and some commands accept a number in place of a name. `examine me` shows your own number.

A closed container keeps what is inside it to itself until it is opened, so `examine` says "The oak chest is closed." in place of the "Contents" line. A room lists its exits on a line of their own after the people and things in it:

```text
> examine here
first room (#14), owned by Wizard.
A plain room with a doorway to the north.
Contents: Wizard, a brass lamp, an oak chest, Ada and Bob.
Exits: north.
```

## Moving between rooms

Rooms are joined by exits. To walk through an exit, type its name. Exits often have a short name too, such as `n` for `north`:

```text
> north
garden
A small walled garden, with a gate to the south.
You see nothing here.
```

When you arrive, you see the room you have walked into, just as if you had typed `look`. `go` followed by an exit's name does the same thing, so `north`, `n` and `go north` all take Ada into the garden.

Exits are named by the people who build the rooms, and not every exit is a direction: a room may have an exit called `ladder`, `door` or `crack`, and the room's description should tell you about it. Only the exits of the room you are in can be used, and the exit's name must be the whole line. A direction with no exit gets:

```text
> west
I don't understand that.
```

`go` on its own gets the same reply, because it needs an exit's name after it.

### What others see

When you leave a room, the people you leave behind see you go, and the people in the room you enter see you arrive. When Ada walks north from the first room into the garden, Bob, in the first room, sees:

```text
Ada leaves north.
```

and anyone already in the garden sees:

```text
Ada arrives from the south.
```

An exit's builder chooses these words, so other exits may say something else, such as "Ada climbs the ladder."
