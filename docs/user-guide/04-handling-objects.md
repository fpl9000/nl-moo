# Handling objects

This chapter shows you how to pick things up, carry them, put them down and hand them to other players, and how to use containers: things such as chests and boxes that hold other things, and that can be opened, closed, locked and unlocked.

## Picking things up and putting them down

To pick something up, type `take` and its name. `get`, `grab` and `pick up` mean the same:

```text
> take lamp
You take the brass lamp.
```

Everyone else in the room sees you do it. Bob, in the same room, sees:

```text
Ada takes the brass lamp.
```

`inventory`, or `i` or `inv` for short, lists what you are carrying:

```text
> inventory
You are carrying a brass lamp.
```

To put something down in the room you are in, type `drop` and its name:

```text
> drop lamp
You drop the brass lamp.
```

The room sees "Ada drops the brass lamp." Things you drop stay where you left them, for anyone to pick up.

Things are named as [Looking and moving around](03-looking-and-moving.md#naming-things) describes: by name, by another name, or by the start of one, so `take brass` takes the brass lamp too.

### When you can't

Some replies explain why something did not happen:

- **"You already have the brass lamp."** You are carrying it already.
- **"You don't have the brass lamp."** You tried to drop something you are not carrying.
- **"Your hands are full."** You are carrying ten things, which is as many as you can. Drop something, or put things into a container you carry; the container counts as one thing however much is in it.
- **"The oak chest won't budge."** Its owner has made it impossible to pick up, as a builder might for a statue or a heavy table.

People and exits are not things you can pick up, and `take Bob` gets "I don't understand that."

## Giving things to other players

To hand something you are carrying to another player in the same room, type `give`, the thing, `to` and the player. `hand` means the same as `give`:

```text
> give lamp to Bob
You give the brass lamp to Bob.
```

Bob sees:

```text
Ada gives the brass lamp to you.
```

and everyone else in the room sees "Ada gives the brass lamp to Bob."

You can give things only to players, and only to players in the room with you. Giving something to a thing gets a refusal such as "The oak chest can't take the brass lamp.", and naming a player who is somewhere else gets "Give the brass lamp to whom?". You can give something to a player who is in the room but not connected; they will find it when they come back.

## Containers

A container is a thing that can hold other things, such as the oak chest. It is either open or closed, and a closed container can also be locked. Most of what you do with a container works only while it is open.

### Opening and closing

Type `open` or `close` and the container's name. Opening a container shows you what is in it:

```text
> open chest
You open the oak chest.
Inside you see nothing.
```

The room sees "Ada opens the oak chest." `close chest` closes it again: "You close the oak chest."

### Putting things in

To put something you are carrying into an open container, type `put`, the thing, `in` and the container:

```text
> put lamp in chest
You put the brass lamp in the oak chest.
```

`into` and `inside` work in place of `in`. The container can be in the room or in your hands, but it must be open:

```text
> put lamp in chest
The oak chest is closed.
```

A container cannot be put inside itself: "You can't put the oak chest inside itself." If you are not carrying the thing, you get "You don't have the brass lamp.", or "You don't have any sword." when nothing near you has that name.

### Taking things out

Once something is in a container, it is no longer near you in the sense of [Naming things](03-looking-and-moving.md#naming-things), so `take` on its own does not find it:

```text
> take lamp
I see no lamp here.
```

To take it out, name the container as well. Any of these works, as long as the container is open:

- `take lamp from chest`, or `get lamp from chest`
- `take lamp out of chest`
- `remove lamp from chest`

```text
> take lamp from chest
You take the brass lamp from the oak chest.
```

The room sees "Ada takes the brass lamp from the oak chest." If the container holds nothing by that name, you are told so:

```text
> take sword from chest
There is no sword in the oak chest.
```

With "the", the reply is "The oak chest doesn't hold the sword." A closed container gets "The oak chest is closed." To see what is in a container without taking anything out, open it: opening shows what is inside.

### Carrying a container

A container is a thing like any other, so you can pick it up, with everything in it, and carry it about:

```text
> take chest
You take the oak chest.
> inventory
You are carrying an oak chest.
> open chest
You open the oak chest.
Inside you see a brass lamp.
```

You can open, close, fill and empty a container while you carry it, just as when it stands in the room.

### Locking and unlocking

A closed container can be locked, so that nobody can open it until it is unlocked again. Type `lock` or `unlock` and the container's name. You must close a container before you lock it:

```text
> lock chest
You need to close the oak chest first.
```

Who may lock and unlock a container depends on whether it has a key:

- **A container with a key** can be locked and unlocked by anyone who is carrying the key. The key is an ordinary thing, chosen by the container's owner; anything can be the key.
- **A container with no key** can be locked and unlocked only by its owner, the player who made it.

In this example, the chest's owner has made the brass lamp its key. Ada closes the chest, and without the lamp she cannot lock it:

```text
> close chest
You close the oak chest.
> lock chest
You don't have the key.
> take lamp
You take the brass lamp.
> lock chest
You lock the oak chest.
```

The room sees "Ada locks the oak chest." Now Bob, who has no key, can neither open the chest nor unlock it:

```text
> open chest
The oak chest is locked.
> unlock chest
You don't have the key.
```

On a container that has no key and is not yours, `lock` and `unlock` name the only player who may use them, as in "Only Wizard can lock the oak chest."

## Things with commands of their own

The commands in this chapter work on every ordinary thing and container in a world. Things that players build can also answer to commands of their own, such as a lamp that can be rubbed or a bell that can be rung, and they can change how the commands above behave for them. A thing's description is the place to look for hints of what it can do.
