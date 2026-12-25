# Hardware and other devices

AnaNAS runs on Debian 13 with systemd. The two tested devices are the DS218+ (x86-64, Celeron J3355) and the DS213j (ARMv7, 512 MB RAM). Other devices are expected to work with adjustments:

| Architecture | Examples | Status |
|---|---|---|
| `amd64` | PC, mini PC, DS218+ | tested (DS218+) |
| `armhf` | Raspberry Pi 2 and newer with a 32-bit system, DS213j | tested (DS213j) |
| `arm64` | Raspberry Pi 3, 4 and 5 with a 64-bit system, other ARM boards | built, not tested on real hardware |

ARMv6 devices (Raspberry Pi 1 and Zero) are not supported.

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
