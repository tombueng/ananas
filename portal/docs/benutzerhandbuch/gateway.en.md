# Gateway

![Gateway](../bilder/en/dark/gateway.webp)

The gateway is the front door for your apps and VMs. It consists of nginx, a web server that sits in front of the apps. It offers HTTPS, lets only certain networks in, limits requests and shows an error page when an app is not running. You find it under **Apps → Gateway**. The technical details are in the admin manual under *App gateway*.

Apps from the [catalogue](katalog.md) then listen on `127.0.0.1` only and can be reached through the gateway alone. The address changes from `http://` to `https://`; the port number stays.

## Why some apps mention the "app gateway"

In the catalogue some apps say that the automatic set-up of their sign-in (SSO) depends on the app gateway. That is this nginx in front of the app: some apps only accept sign-in through the portal over an HTTPS address. The portal can therefore set it up only once the app is behind the gateway. Without the gateway the app's local sign-in applies.

## Putting an app behind the gateway

1. On the **Gateway** page choose **Access…** for the app (or use the app's card in the [catalogue](katalog.md)).
2. Check at the top that a valid **certificate** is shown. Without one the app stays on its own port. You get certificates in the [certificate assistant](assistenten.md#certificates).
3. Set **Who may reach it**: *Home network* (default), *Tunnel network (backup partner)*, *Internet*, and more networks as CIDR (for example `203.0.113.0/24`, one per line).
4. For apps without their own sign-in, turn on **Portal sign-in in front**: visitors must then sign in to the portal first.
5. Under **Limits** change requests per second, simultaneous connections, largest upload and time limit if needed.
6. **Turn on gateway**, then **Test**. **Preview of the nginx file** shows beforehand what will be written.

If you leave out the home network you get a warning: you could lock yourself out from here.

## Adding a VM or any address

1. Choose **Add address** and pick the kind: *App*, *VM*, *Stack* or *Address*.
2. Give it a **short name** (a-z, 0-9, hyphen).
3. For a VM, **Propose from libvirt** suggests the address of the web interface, such as `192.168.1.147:8123` for Home Assistant. This means the web interface, not the console. If the VM is off, no address is known.
4. Set networks and limits as above and save.

**Mode:** *Own HTTPS port* always works. *By name on port 443* needs a certificate that covers the name; it does not exist for catalogue apps.

## Taking over existing nginx sites

**Take over existing nginx sites** reads the active nginx sites of the NAS and proposes them as services. Looking changes nothing. **Take over** creates a gateway service. You must turn the old site off first if it uses the same port. *not importable* means the site does not fit the scheme (for example several targets).

## The error page

If an app is not running, the gateway shows its own page instead of a bare browser error. It names the state: *running*, *starting*, *stopped*, *port closed* or *not reachable*. Under *Extra line on the error page* you can add a sentence, such as whom to call.

## Blocking direct access to VMs

A VM on the bridge can also be reached directly in the home network, which bypasses the gateway. The switch **Block direct access to the VM web port** keeps other machines from doing so; only the NAS itself and nginx get through.

1. Turn the switch on for the VM service and save.
2. In the section **Block direct access to VMs** below, look at the rules and choose **Load rules (fall-back in 90 s)**.
3. Check that the VM still works through the gateway and choose **Keep rules**. Otherwise the NAS removes the rules by itself after 90 seconds. **Revert** works at any time.

Mobile apps that use the direct address stop working after blocking. Switch them to the gateway address.

## If something does not work

- **The page says the gateway is not available:** nginx or a certificate is missing on this device (for example on the DS213j). The apps stay on their direct ports.
- **The app cannot be reached after turning it on:** Use the new `https://` address. Check that your network is ticked under *Who may reach it*. **Turn off gateway** puts the app back on its own port.
- **The browser warns about the certificate:** The certificate does not cover the name you use for the NAS. Check the name in the certificate assistant.
- **The VM does not work after blocking:** Do nothing and wait 90 seconds; the rules are then gone. Or choose **Revert**.
