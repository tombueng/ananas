# Virtual machines

![Virtual machines](../bilder/en/dark/vms.webp)

Here you see the virtual machines (VMs) of the NAS, for example Home Assistant. They run with libvirt/KVM.

## Shown

- **State:** running, off, shutting down, paused, crashed.
- **vCPUs and RAM** assigned to the VM.
- **Starts with the NAS** when the VM starts automatically at boot.

## Operating

- **Start** switches an off VM on.
- **Shut down** sends the guest the shutdown signal, like a short press on its power button. The guest shuts down cleanly. If it does not react (e.g. because it hangs), force it off in Cockpit.
- **Restart** restarts the guest.
- **Open screen** shows the VM's screen right in the portal. Keyboard and mouse then go to the VM. At the top are *Ctrl Alt Del* and *Full screen*. The screen loads only when opened (about 200 kB) and runs over an encrypted connection to the portal.
- **Serial console** shows the VM's text console (ttyS0). Type lines at the bottom; *Ctrl C* stops a program. The guest needs a login on ttyS0 for this.
- **Cockpit** opens the VM there: settings, snapshots, devices.

The portal asks before shutting down or restarting.

## Creating a Home Assistant VM

**Create Home Assistant VM** (top of the page) downloads the official Home Assistant OS image from GitHub, creates a VM from it and starts it. You choose the name, memory, processor cores and the network bridge; the VM gets its own address in that network. Nothing on your disks changes except the new image file.

![Create Home Assistant VM](../bilder/en/dark/detail-vm-haos.webp)

It runs as a job with a log: download (the checksum is compared when GitHub publishes one), unpack, create the VM, start it. If a step fails the portal removes what is half done. After the start Home Assistant needs a few minutes for its first setup; then open it on port 8123 of the VM's address. The VM starts with the NAS.

Requirements: an amd64 machine with KVM (`/dev/kvm`), `libvirt`, `xz`, UEFI firmware (`ovmf`), a network bridge (see Network) and about 8 GB free in the image folder (`vms.image_dir`). The dialog says what is missing.

## Other VMs

Create other VMs in **Cockpit** under *Virtual machines*. They show up here automatically.

## When libvirt is not reachable

```
systemctl status libvirtd
systemctl status nasportal-helper
```

## Protecting a VM: creating a snapshot

A snapshot freezes the state of all of a VM's disks. To create one:

1. **Shut the VM down.** The portal takes snapshots only of VMs that are off.
2. Under the VM open **Snapshots…**.
3. Enter a **name** (letters, digits, `. _ + -`) and optionally a description, then **Create snapshot**.

The list also shows automatic snapshots (*automatic*). **Delete** removes a snapshot for good. Snapshots marked *external* are only displayed by the portal. **Restore…** does not run anything itself but shows the commands an administrator runs on the NAS: everything the VM has written since the snapshot is lost.

**Before shutdown or restart** the portal can take a snapshot itself (default: off). It then shuts the VM down first on *Shut down* and *Restart* and creates a snapshot named `auto-…`; a restart takes correspondingly longer. You also set how many automatic snapshots are kept (1 to 20).

## Cloning a VM

1. Shut the VM down, choose **Clone…**.
2. Enter a **name for the clone** and **Start cloning**.

The clone gets its own disks, its own MAC address and its own UUID and starts switched off. The portal checks beforehand that enough space is free.

## Access through the gateway

**Access…** puts the VM's web interface behind the [gateway](gateway.md), with network filter and an error page that shows the state of the VM.

## If something does not work

- **"No snapshots supported":** The VM has a disk that is not qcow2, or no disk of its own. A clone or Cockpit helps then.
- **Create or clone is greyed out:** The VM is still running. Shut it down first.
- **"Cloning needs virt-clone on the host":** The administrator installs `virtinst`.
- **Not enough space to clone:** Free space first, see [Storage](speicher.md).
