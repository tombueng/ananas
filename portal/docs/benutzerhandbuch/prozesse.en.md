# Task manager

![Task manager](../bilder/en/dark/processes.webp)

The task manager shows what is running on the NAS and what it uses: the **performance** of the whole device at the top, below it every program with a plain name, one sentence of description and a live curve. If a program hangs, you can end it here, restart a service or lower its priority.

All curves show only the **last two minutes** and live in the memory of the browser. Nothing is recorded or stored; if you want the course over days, see [Performance history](verlauf.md). While the window is not open and visible, it does not query the NAS either.

## Performance

Four tiles, like the performance view of Windows. A click selects one; its large graph and the details appear below. The arrow next to **Performance** collapses the whole area; one line with the two most important values remains.

| Tile | What you see |
|---|---|
| **Processor** | Utilisation of all cores, a curve per core, clock speed (if readable), load of the last 1, 5 and 15 minutes, uptime, temperatures, number of processes, threads, running containers and virtual machines |
| **Memory** | A bar of *In use*, *Cached*, *Buffers* and *Free*, plus *Available for programs*, shared memory, swap used and free, and the six biggest consumers (a click opens them) |
| **Disks** | per disk read and write per second as a graph and how many percent of the time the disk is busy |
| **Network** | per port and per WireGuard tunnel received and sent, for ports with the real link speed. The virtual interfaces of containers and VMs stay hidden |

Moving the pointer over a large graph (or the arrow keys when it has focus) reads the values of that moment; the line above the chart announces them for screen readers too.

At the top right you choose how often it refreshes: every 1, 2, 5 or 10 seconds, or **Pause** so nothing moves while you read. The NAS reads its process table at most every 2 seconds; *every 1 s* therefore only repeats the last reading. If the browser tab is in the background, the display pauses by itself.

## The list: names, descriptions, groups

Instead of `qemu-system-x86_64` it says **VM “homeassistant”** with the sentence *Home Assistant OS: the home automation runs as its own virtual machine*. The NAS gets name and description in this order:

1. its own **table** of the known programs of this NAS (Samba, nginx, Docker, libvirt, Kopia, WireGuard, the portal's services, databases in containers, Immich, Paperless …); for virtual machines the libvirt name is included,
2. the **description of the systemd service**,
3. for **containers** name, image and Compose project from the Docker labels,
4. for **kernel threads** an explanation by name pattern (`kworker`, `ksoftirqd`, `jbd2`, `btrfs-…`),
5. the **description of the Debian package** of the program,
6. finally the program name.

In the **details** you see where both come from (*Known program*, *Description of the service*, …). The raw name stands small behind the name, the command line is in the details.

### Three views

| View | Shows |
|---|---|
| **Groups** | A tree: *Applications* (Compose projects such as Paperless or Immich, virtual machines), *System services*, *User programs* (by user) and *Kernel*. Every group can be expanded and collapsed and shows sums for CPU, memory, read and write, the number of processes and a curve of its own. Groups start collapsed; **Open all** and **Close all** help. |
| **List** | All processes flat, sorted by the chosen column |
| **Process tree** | Parents and children: who started whom |

### Search, filter, sort

- The **search field** searches name, description, command line, user, service, container and process number. In the groups view it expands everything that matches.
- **Filter**: *only active* (using processor or disk), *only mine*, *show kernel threads* (in the groups view *Kernel* always appears as a collapsed group) and the group (applications, system services, user programs, kernel).
- A click on a **column heading** sorts, a second click reverses.
- **Columns** chooses: curve (last 2 minutes), CPU, memory, memory in percent, threads, read/s, write/s, open files, start, user, PID, state. In a narrow window the list hides the less important columns by itself.
- The browser remembers view, columns, sorting, filter, refresh rate and the opened groups.

**CPU** is the share of the whole device: 100 % means all cores are fully used. On a NAS with two cores a program that fully occupies one core therefore shows 50 %. **Read** and **write** count what really comes from or goes to the disk; **open files** and the disk figures are read by a helper with administrator rights, without it they are missing.

## Details of a process or group

A click on a row opens the details on the right (on the phone and in narrow windows they replace the list, **Back to the list** returns):

- name, description, state and the actions,
- large live graphs for CPU, memory, read and write, threads,
- command line (with copy), program file, working folder, user, start and running time, priority, service, container (image, Compose service) or VM, control group, memory details,
- parents and children; a click jumps to that process,
- network connections and open files (administrators only).

For a group the sums and the list of its processes are shown instead.

## Actions

All actions are for administrators, ask first and appear with your name in the audit log (see [Logs](protokolle.md)). The NAS runs them through its helper service with fixed arguments, never through a shell.

| Action | What happens |
|---|---|
| **End** | The program is asked to quit (SIGTERM). It can still save and clean up. |
| **Force end** | The program is stopped immediately (SIGKILL) and cannot save anything. Only use it when *End* did not help. |
| **Restart / stop service** | For the systemd service the process belongs to (or the group). Critical services (SSH, Samba, nginx, Docker, libvirt, the portal …) additionally require you to type the service name. |
| **Restart container** | Restarts the Docker container (or all of the group). |
| **Priority** | Changes the nice value from −5 (high) to +19 (low). A lower value leaves more computing time to other programs, useful for a copy job that slows the NAS down. |
| **Manage VM** | You start and stop virtual machines on the [Virtual machines](vms.md) page. The task manager does not end their process. |

- Unsaved data of the program may be lost when it ends. If the process belongs to a service, systemd may start it again right away.
- Before every action the NAS checks that the number still belongs to the same program. If it has ended in the meantime and the number was reused, nothing happens.

### Protected processes and services

Some have no buttons, and the NAS refuses the action itself. Without them the system does not run or you lock yourself out of the portal:

- process 1 (`systemd`) and the kernel threads
- the journal (`systemd-journald`), `systemd-udevd`, `systemd-logind` and all other services starting with `systemd-`
- the system bus (`dbus-daemon`, `dbus-broker`) and `polkit`
- the portal itself (`nasportal`) as a process and the portal's helper (`nasportal-helper`) also as a service

You can restart the *service* `nasportal` after the additional confirmation; the page then does not load for a moment. On the console the same works with `sudo systemctl restart nasportal`.

## If something does not work

- **Buttons are missing or grey:** You are not an administrator, or the process is protected (see above).
- **"End" does not help:** The program does not respond. After a while choose *End immediately*; unsaved data is lost.
- **The process is back at once:** A service restarts it. Stop the service, not the process.
- **The action is refused:** The process number now belongs to another program. Reload the list.
