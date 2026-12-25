# Catalogue

![Catalogue](../bilder/en/dark/catalog.webp)

The catalogue lists checked apps that run on this NAS, with licence, memory needs and the ports they use.

## Installing an app

1. Find the app under **Available**, or filter by category.
2. **Install** shows what happens: folder under `/volume1/docker/<app>`, memory, ports and licence. Some apps have a notice you must accept.
3. **Install <app>** pulls the image and starts the app as a stack in Dockge. Progress is shown in the jobs tray at the top right.
4. If the app creates an **initial password**, it appears right away in a window of its own, and only this once. It is neither in the job log nor in the audit log. **Copy** or **Save as file**, ideally into a password manager, tick *I have written down the credentials* and press **Continue to the installation**. Until then the window cannot be closed with Esc or by clicking beside it.
5. When done, the job log shows the app's address. Change the initial password in the app itself after the first sign-in.

!!! note "Reinstalled, data kept"
    If you reinstall an app whose folder is still there, the portal shows the previous initial password once more.

If **Install** is greyed out, a port is taken or the folder belongs to an app that did not come from the catalogue. The reason is on the card.

## Game servers

Game servers (category *Spiele*: Minecraft Java and Bedrock, Valheim, Terraria, Palworld) have no web interface. Instead of a link the card shows the **ports** with protocol (TCP or UDP) and a hint on how players connect, for example `<NAS>:25565`. For players outside your home network it says **port forward in the Fritzbox needed**: set up the listed ports under [Port forwards](assistenten.md#port-forwards). There is no gateway (HTTPS, network filter) for these apps, and **Access…** is missing. For Minecraft, installing means you accept Mojang's EULA. Memory is limited (Minecraft Java: 2 GB of Java memory and a 3 GB limit, changeable in the file `.env`). Palworld needs at least 8 GB, which is tight on the DS218+ with 10 GB. The world is backed up as well; for Minecraft Java and Palworld the backup saves it first (`save`).

## Removing

**Remove** stops the app and deletes its containers. Folder and settings stay; a later installation reuses them. *Also delete the image* frees the image's space too, unless another container needs it.

## Logos

The catalogue deliberately shows neutral symbols. The apps bring their own logos once they run.

## An app's card

Every app has its own **icon** and a **long text**. A click on the card shows what the app is for, its main functions and notices (memory, registration, sign-in).| Shown on the card | Meaning |
|---|---|
| **Runs on: …** / greyed out with *Does not run on this device* | Which processor architectures the image exists for. Apps that do not run on this device (for example on the DS213j with 32-bit ARM) cannot be installed. |
| **Portal SSO active** | The app signs you in with your portal account, see below. |
| *local accounts* / *no SSO support* | The app has its own sign-in. |
| *Adaptation incomplete* / *SSO not automated yet* | The portal could not finish the sign-in setup or cannot do it for this app; the notice has the instructions. |
| **Backup** | How the portal backs this app up (see below). |

## Signing in with the portal account (SSO)

For many apps the portal sets up sign-in through the [sign-in service](anmeldedienst.md) after installation. You then sign in with your portal account; registration and, where possible, local sign-in are turned off. If the adaptation does not complete, **Run adaptation again** checks the app, brings it to the wanted state and shows the **log of the last run**. The app is restarted only if something changes; if it does not start afterwards, the portal restores the old state. With the option *Also turn off local sign-in* only the portal sign-in remains; the app's instructions describe an emergency access.

## Backing up the app

Under **Backup** you see how the app is backed up:

- *Database dump*: Before every backup the portal writes the database to a file so it does not end up half-written in the backup. Below you see the **last dump** with time and size, *skipped* or *failed* with the reason, or *no dump yet*.
- *Exclusions*: caches and thumbnails that are not backed up.
- *App stops while copying*: With this kind the app is briefly unavailable.
- *files only, as they are*: no special procedure needed.

More under [Backup](sicherung.md#backing-up-apps-database-dumps).

## Access and load

**Access…** on the card puts the app behind the [gateway](gateway.md): HTTPS, network filter, error page. **Load** shows processor, memory, network and drive of the app over time; the history service measures every minute. New apps have no readings at first.

## If something does not work

- **Install is greyed out:** The reason is on the card: port in use, folder belongs to another app, or the device has the wrong processor architecture.
- **The start password is gone:** It appears only once. Change it in the app, or remove the app and install it again (folder and data stay, the start password is shown once more).
- **Portal sign-in does not work:** *Run adaptation again* and read the log. In the [sign-in service](anmeldedienst.md) check that the provider is running and you belong to the allowed group.
- **After turning on the gateway the `http://` address is dead:** Use `https://` with the same port, see [Gateway](gateway.md).

![Install an app](../bilder/en/dark/detail-katalog-installieren.webp)
