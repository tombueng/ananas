# Hardware and other devices

> [!WARNING]
> **Experimental.** Only the DS218+ and the DS213j are tested. Every other device is an untried assessment; expect to do your own debugging.

AnaNAS runs on Debian 13 with systemd. The two tested devices are the DS218+ (x86-64, Celeron J3355) and the DS213j (ARMv7, 512 MB RAM). Other devices are expected to work with adjustments:

| Architecture | Examples | Status |
|---|---|---|
| `amd64` | PC, mini PC, DS218+ | tested (DS218+) |
| `armhf` | Raspberry Pi 2 and newer with a 32-bit system, DS213j | tested (DS213j) |
| `arm64` | Raspberry Pi 3, 4 and 5 with a 64-bit system, other ARM boards | built, not tested on real hardware |

ARMv6 devices (Raspberry Pi 1 and Zero) are not supported.

## Which older devices could work

A clear statement first: **only two devices have been tested, the DS218+ and the DS213j.** Everything else in this table is an assessment from public information (which processor a model has, and which processors Debian 13 and the Linux kernel support). It is not a promise. "Should work" means: nothing we know of rules it out, but the device needs its own way to boot Debian, and every device needs its own check.

Debian 13 officially supports `amd64`, `arm64`, `armhf` (ARMv7), `ppc64el`, `riscv64` and `s390x`. `armel` (ARMv5) exists only for upgrades, not for new installations, and 32-bit `i386` only as an add-on on 64-bit PCs ([Debian 13 release information](https://www.debian.org/releases/trixie/)). AnaNAS is built for `amd64`, `arm64` and `armhf`. At least 512 MB of RAM are needed (the DS213j runs with exactly that).

| Verdict | Processor family | Typical models | Why |
|---|---|---|---|
| **Tested** | Intel Celeron J3355 (`amd64`) | DS218+ | runs in daily use |
| **Tested** | Marvell Armada 370 (`armhf`, 512 MB) | DS213j | runs in daily use |
| Should work | Intel Celeron / Pentium (Apollo Lake, Gemini Lake, Braswell), `amd64` | DS216+, DS716+, DS916+, DS418play, DS718+, DS918+, DS620slim, DS1019+, DS220+, DS420+, DS720+, DS920+, DS1520+ | normal PC processors; Debian runs on them. The open question is booting from the internal flash or a USB stick |
| Should work | Intel Atom C2000 / C3000 (Avoton, Denverton), `amd64` | DS415+, DS1815+, DS1817+, DS1618+, DS1819+ | same as above; server-class boards |
| Should work | Older Intel Atom D-series, 64-bit (Pineview, Cedar View), `amd64` | DS1010+, DS1511+, DS712+, DS713+, DS1513+, DS1813+ | 64-bit, but old and slow; check RAM (often 1 to 2 GB) and that the BIOS can boot from USB |
| Should work, needs device work | Marvell Armada 370 / XP / 375 / 38x (`armhf`) | DS115j, DS214, DS215j, DS414, DS116, DS216, DS216j, DS218j, DS416j, DS419slim | the kernel supports these processors and Debian builds `armhf`, as on the DS213j. Each model needs its own boot setup and possibly its own device description; not every model has one in the kernel |
| Should work, needs device work | Marvell Armada 3720 (`arm64`) | DS119j, DS120j | processor is supported by the kernel; nothing tried |
| Unclear | Realtek RTD1296 (`arm64`) | DS118, DS218, DS418, DS220j, DS420j | the kernel has a device description for the DS418, but we do not know how complete the drivers (network, SATA, USB) are. Careful: **DS218 is not DS218+**, the DS218+ is the tested Intel model |
| Unlikely | Annapurna Alpine AL-212 / 314 / 514 (`armhf`) | DS215+, DS416, DS715, DS1517, DS1817 | kernel support is only basic |
| Unlikely | Other special ARM processors | DS414j, DS216play | not researched; no known kernel support |
| **No** | Marvell Kirkwood (ARMv5, `armel`) | DS111, DS112, DS211, DS212, DS411, DS413j | Debian 13 does not install on `armel`, there is no AnaNAS build, and these models have 128 to 256 MB of RAM |
| **No** | Freescale QorIQ / PowerPC | DS213+, DS413, DS109, DS209, DS409 | Debian 13 has no 32-bit PowerPC port |
| **No** | Intel Atom CE5300 (32-bit x86) | DS214play, DS415play | Debian 13 has no 32-bit-only installation |

Other devices follow the same rule: a 64-bit PC processor (mini PCs, Ugreen, QNAP and other `amd64` NAS) should work, a Raspberry Pi 4 or 5 with a 64-bit system should work (nothing tried), and ARM boards depend on whether the kernel supports their processor. PowerPC, ARMv5 and 32-bit-only x86 devices do not work.

Which model has which processor can change between revisions of the same model. Check the processor of your own device first (`uname -m` and the CPU model in the device's information page) before you plan anything. Getting Debian onto the device is the hard part and is different for every model; there is no generic guide yet. A report of what you tried helps everybody (see below).

## What depends on the device

- **LEDs, fan, buzzer, buttons, temperatures:** every device wires them differently. Without a device-specific helper the portal simply hides the Hardware page. A helper is a small service that writes a state file every few seconds and reads commands from a file; see [portal/docs/admin/installation.md](portal/docs/admin/installation.md) (section "Gerätespezifische Hardware") and `[hardware]` in the [configuration reference](portal/docs/reference/config.md).
- **Disks:** names, bays, SMART access through USB bridges, spin-down and which disk is the system disk differ. Several defaults assume the data volume is mounted at `/volume1`; change `accounts.home_base`, `stacks.roots` and related paths if yours is elsewhere.
- **Power:** wake-on-LAN, power schedules and UPS support depend on the board and its firmware.

## Please send in your device data

To add support for more devices we need real data from them. If you run AnaNAS (or just want to see whether it could run) on another device:

1. Run the report script (read-only, needs no root rights, but gives more with `sudo`):

   ```bash
   sh tools/hardware-report.sh > hardware-report.md
   ```

2. Open the file and read it. It contains device model, CPU, kernel, disks (model and size, **no serial numbers**), LED, fan, temperature and GPIO/I²C entries, and kernel messages about them. It does not contain host name, addresses, MAC addresses, users or file names. Remove anything you do not want to share.
3. Open a "Hardware report" issue and attach the file. Add which functions work, which do not, and what you changed.

Reports of devices that do **not** work are just as useful as reports of those that do.
