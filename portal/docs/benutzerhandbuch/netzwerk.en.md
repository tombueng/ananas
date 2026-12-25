# Network

![Network](../bilder/en/dark/network.webp)

This page shows how the NAS is connected: ports, addresses, router and name resolution. **Edit network** changes the most important settings.

## How to change address, router, DNS or name

A wrong network setting can cut the NAS off the network. Therefore it reverts every change by itself unless you confirm it from the new address within 90 seconds.

1. Press **Edit network**.
2. Choose *Fixed address* or *From the router (DHCP)* and enter address with prefix (for example `192.168.1.52/24`), gateway, DNS servers, host name and MTU.
3. **Preview** shows warnings, the affected devices (such as the Home Assistant VM on br0) and exactly what changes in the settings files.
4. **Apply and confirm**: the browser switches to the confirmation page at the new address. With a new address the browser first shows its certificate warning, which you must accept. The page then confirms by itself and shows the remaining time in large type.
5. *Applied.* means the new settings are in effect. Then sign in at the new address.

Without confirmation the old settings apply again after 90 seconds, even if the portal itself no longer runs. While a change waits, every page shows a notice with the remaining time and **Revert now**.

!!! warning "DHCP"
    With DHCP the new address is unknown in advance. This only makes sense if the router always gives the NAS the same address.

If the settings cannot be edited safely (for example several addresses on one port), the page shows the reason and stays read-only.

## Overview

| Field | Meaning |
|---|---|
| Host name | Name of the NAS on the network (e.g. `nas1`, reachable as `nas1.local`). |
| Router (IPv4/IPv6) | The device the NAS uses to reach the internet, usually the Fritzbox. |
| DNS servers | Who translates names into addresses. With *systemd-resolved* the NAS asks a local service that forwards to the listed servers. |
| Search domain | Appended to short names (e.g. `fritz.box`). |

## Ports

- **Bridge (br0):** a virtual switch inside the NAS. The NAS's IP address lives here; the network port and virtual machines (e.g. Home Assistant) are attached as *ports*. That way the VM gets its own address in the home network.
- **Ethernet (eth0):** the network socket. As a *port of br0* it has no address of its own.
- **State:** *connected* means cable plugged in and link up; *disconnected* means no cable or the other end is off.
- **Speed** is negotiated with the switch; 1 Gbit/s is the maximum of the DS218+. 100 Mbit/s usually means a bad cable.
- **IPv6** lists all addresses; *local only* (fe80::…) only works on the local segment.
- **Traffic** counts since boot, **Now** is the current rate.

Virtual ports of Docker and VMs (`veth…`, `vnet…`, `docker0`) are hidden.

## Firewall and automatic ban

Under **Firewall** the NAS blocks addresses that repeatedly send wrong passwords or SSH sign-ins. See [Firewall and automatic ban](firewall.md).

## If something does not work

- **After a network change the NAS cannot be reached:** Do not confirm the change; it is reverted automatically after the waiting time.
- **An address no longer gets into the portal:** It may be blocked in the [firewall](firewall.md). You can lift the ban there.
