# Overview

![Overview](../bilder/en/dark/dashboard.webp)

The overview says in one sentence how the NAS is doing and shows what it did in the last 24 hours.

## The state in one sentence

At the top is the drawing of the device with its lights, like on the real box: Status, LAN, Disk 1 and Disk 2. Next to it is the state, for example *All running.* or *Running, with one notice.*, and a sentence about it: which apps respond, how old the latest snapshot is, how warm the drives are.

Below are running jobs (blue light) and notices that need you, each with a button that leads straight there.

## The colours

The whole portal speaks the language of the device lights:

| Light | Meaning |
|---|---|
| green | running, all fine |
| amber | needs your attention |
| red | fault, something does not work |
| blue | a job is running, or something you can press |
| hollow | off, empty or not set up yet |

The rail on the left shows a light for each area too. A number next to it counts open notices.

## First steps

On a new NAS the overview shows the card **First steps**: things that should be done once, for example *Set up two-factor login*, *Set up notifications*, *Set up Immich*, *Create Dockge account* or *Arcane only through the portal*, *TLS certificate* or *Home Assistant backup*. At the top is the progress, such as *3 of 8 done*, with one light per item.

- Each open item has one sentence, the result of the check and one button that leads exactly there. Apps such as Immich or Dockge open in a new tab.
- The NAS checks by itself whether an item is done and ticks it off. If something cannot be checked, it says so (hollow light).
- What is already shown as a notice above the card is not repeated.
- **Hide** removes one item, **Hide all** the whole card. This applies to your account on all devices. Bring everything back with `Ctrl` + `K` and *Show first steps again*.

Once every item is done or hidden, the card disappears.

## Device now

The narrow band shows processor, memory, network, drive temperature and fan with the last 24 hours. A click leads to the [resource history](verlauf.md) or [hardware](hardware.md).

## The last 24 hours

The track shows on a time axis up to *now*:

- **System:** restarts, updates, changes in the portal.
- **Jobs:** long tasks such as restoring or checks, blue while they run.
- **Snapshots:** one mark per hourly version.
- **Warnings**, if there were any.
- **Network:** how much was transferred.

Below, the most important events are listed in words. Hovering over a mark shows what happened.

Package updates name the packages with old and new version; with more than three packages, the counts and the first names. A click expands the update: every package with its version before and after, who started it and how long it ran. **Changes** shows per package the changelog entries of exactly this update (read locally on the NAS), with links to CVEs, Debian bugs, tracker.debian.org and the security tracker. The [update history](update-verlauf.md) lists all updates.

## Areas and apps

The areas sum up every part of the portal in one line each. On the right are the apps as tiles; a click opens the app in a new tab.

!!! tip "When opened for the first time"
    Once per session the device drawing powers up like the NAS at start. With *reduce motion* set in the operating system you see the final state right away.
