# Firewall and automatic ban

![Firewall and automatic ban](../bilder/en/dark/firewall.webp)

The page **Network → Firewall** blocks an address for some time when it repeatedly sends wrong passwords or failed SSH sign-ins. This protects against password guessing. The function is **off by default**. The home network, the tunnel network, the NAS itself and the emergency accesses (SSH port 2200, unlock port 2222) are never blocked.

## Turning the guard on

1. Choose **Activate …** and read the question. The rules are loaded at once.
2. Check that the portal still works and press **Confirm and keep** within the time shown. Without confirmation the NAS returns to the previous state by itself. **Back** does that immediately.
3. The state at the top reads *Active*, *Loaded, waiting for your confirmation*, *Off* or *Wanted but not loaded*. The last one means the rules were not loaded after a restart; load them again with **Activate …**.

**Emergency off** turns the guard off and lifts all bans. It stays off afterwards until you activate it again.

## When is an address blocked?

Under **Rules for automatic bans** you set:

- the **source**: *login bans* (too many wrong passwords at the portal) and optionally *failed SSH sign-ins*,
- how many failed attempts **within how many minutes** count,
- the **length** of the first ban and the **longest ban** in hours.

Every repeat doubles the time up to the longest ban. A quiet week resets the count.

## Viewing, lifting and setting bans

- **Current bans** shows address, reason, source, time left and start. **Lift ban** lets the address in again at once; if it keeps failing, it is blocked again, for longer.
- **Block address** blocks by hand: an IPv4 address (network at least /24) or IPv6 (at least /64), minutes and an optional reason.
- **Latest events** lists what happened, for example *blocked* or *refused (protected)*.

## If something does not work

- **You locked yourself out:** The home network and tunnel are protected. If you come from the internet, wait for the time left or ask an administrator to lift the ban. On the NAS: `sudo nasportal guard off`.
- **"Blocking only works with an active guard":** Activate and confirm first.
- **An address cannot be blocked:** It belongs to the home network, the tunnel or the NAS itself (*refused (protected)*).
- **After a restart everything is open again:** The guard was not confirmed. Activate it and confirm this time.
