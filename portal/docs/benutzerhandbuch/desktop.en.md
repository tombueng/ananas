# Desktop

On a large screen with a mouse the portal shows a desktop: every app opens in its own window, and several windows can sit side by side. The taskbar is at the top; icons and widgets lie on the background.

The desktop is used from a window width of 1024 pixels and with a mouse or touchpad. On phones and in narrow browser windows the portal shows the familiar pages one after another (see [Classic view](#classic-view)).

## Taskbar

From left to right:

| Element | Action |
|---|---|
| **Start** (pineapple and device name) | Opens the start menu with all apps. |
| App buttons | Pinned apps and all open windows, one button per app. A click brings the window to the front, a second click minimises it. A short line under the button marks an open window, a long blue one the window in front. |
| Magnifier | Search for pages, apps and commands, like `Ctrl` + `K`. |
| Blue light with a number | Background tasks currently running. Only shown while there are any. |
| Bell | Opens the [notifications](#notifications). The number counts warnings and problems; it turns red as soon as there is a problem. |
| Clock | Time and date. |
| Circle with your initial | Account menu: *My account*, *Appearance*, language, *Classic view*, *Help*, *Sign out*. |

Right-clicking an app button offers *Pin to taskbar* or *Unpin from taskbar*, *Add to desktop* and, for open windows, *Close*.

## Start menu

**Start** or `Alt` + `Shift` + `Space` opens the start menu. It has two groups:

- **System:** the portal's own apps, for example Overview, Files, Container manager, Task manager, Settings, Sign-in service, Assistants.
- **Apps:** the app tiles from the configuration (Immich, Paperless, Cockpit …), each with a light showing whether the app answers.

The search field has the focus right away; `Enter` starts the first match. Right-clicking an app (or pressing the context menu key) offers *Open*, *Pin to taskbar*, *Add to desktop* and, for apps from the configuration, *Open in new tab* or *Open in a window*. In the menu the arrow keys select, `Enter` runs, `Esc` closes.

## Windows

Every app has at most one window. Opening it again brings its window to the front. A link in the portal opens the window of the app the page belongs to; *Storage*, for example, opens the **Settings** window.

- **Settings** combines Storage, Network, Updates and power, Hardware and fan, Scheduled tasks and Notifications in one window; the sections are listed on the left.
- **Assistants** also contains Certificates, Port forwards, Backup partner and Phone VPN (see [Assistants](assistenten.md)).

The light in the title bar shows the state of the area the app belongs to.

| What | How |
|---|---|
| Move | Drag the title bar. |
| Resize | Drag an edge or a corner. |
| Minimise | The button with the line, or click the app button in the taskbar while the window is in front. |
| Maximise and restore | The button with the frame, double-click the title bar, or drag the window to the top edge. |
| Snap | Drag the window to the left or right edge of the screen: it fills that half. A shaded area shows beforehand where it will go. |
| Unsnap | Drag a maximised or snapped window away by its title bar: it gets its previous size back. |
| Close | The button with the ×. |

When the browser window gets smaller, windows move so that their title bars stay within reach.

### Keyboard shortcuts

| Key | Action |
|---|---|
| `Alt` + `Shift` + `↑` | Maximise the window in front |
| `Alt` + `Shift` + `↓` | Restore a maximised or snapped window, otherwise minimise it |
| `Alt` + `Shift` + `←` / `→` | Snap the window in front to the left or right; pressing it again unsnaps |
| `Alt` + `Shift` + `W` | Close the window in front |
| `Alt` + `Shift` + `D` | Show desktop: minimise all windows |
| `Alt` + `Shift` + `Space` | Open and close the start menu |
| `Ctrl` + `K` (Mac: `⌘` + `K`) | Search: pages, apps and commands |
| `?` | Help for the window in front |
| `Esc` | Close the context menu, widget gallery, start menu or notifications |

The other shortcuts are listed under [Keyboard and accessibility](tastatur.md).

### Apps from the configuration

Apps such as Immich or Cockpit run on their own address. Normally they open in a new tab. If the admin has allowed an app to be embedded, it opens in a window on the desktop; the arrow button in the title bar also opens it in a new tab. Which apps can do this is described under [Apps in a window](apps.md#apps-in-a-window).

## Desktop icons and pinning

The desktop holds only the apps you want there; everything else is in the start menu. At first these are Overview, Files, Shared folders, Time travel, Container manager, Backup, Settings and Appearance. Pinned to the taskbar are Files, Container manager, Task manager and Settings.

- **Add:** in the start menu or the taskbar, right-click and choose *Add to desktop* or *Pin to taskbar*.
- **Remove:** right-click the icon and choose *Remove from desktop*; in the taskbar *Unpin from taskbar*. The app itself is not affected.
- Icons line up column by column from the top left.
- When an area needs attention, its icon carries an amber or red light. For apps from the configuration the light shows that the app does not answer.

## Widgets

Widgets keep an eye on the device. Right-click a free spot on the desktop and choose **Add widget**:

| Widget | Shows |
|---|---|
| Clock | Time, date, device name and uptime |
| Processor and memory | Load in percent with history |
| Temperatures and fan | Processor and drive temperatures, fan speed |
| Storage | Used and free space of the three largest file systems, amber from 85 % |
| Notices | The first four open notices with their light |
| Services | *All services are running.* or the failed services by name |
| Containers | Running and stopped containers |
| Network traffic | Receiving and sending with history |
| Backup | Receiving per remote site with last change, and whether sending is set up |

On first start, Clock, Processor and memory, Storage and Notices sit on the right of the desktop.

- **Move:** drag the widget anywhere. It snaps to an 8-pixel grid. With the keyboard: select the widget with `Tab`, then move it 8 pixels with the arrow keys, 64 pixels with `Shift`.
- Widgets in the same column never overlap: when one grows, the ones below move down.
- The arrow `›` at the top right of a widget opens the matching app, for example Container manager.
- The × removes the widget.

## Notifications

The bell in the taskbar opens a sidebar on the right:

- **At the top** are the notices of the NAS (from Pulse or the portal's own checks) with their level (*Problem*, *Warning*, *Note*) and time. **Open** takes you where you can act.
- **Background tasks** lists the latest tasks, blue while they run. A click shows their output.
- **All notifications** opens the notification settings (see [Notifications](meldungen.md)).

`Esc` or a click elsewhere folds the sidebar away.

## Classic view

If you prefer one page at a time, choose **Classic view** in the account menu. The rail with all areas is then on the left, as on a phone. To return to the desktop, choose **Desktop with windows** in the account menu at the top right, or *Layout* under [Appearance](erscheinungsbild.md).

## Layout per user

The portal stores your desktop for your account on the NAS: icons, pinned apps, widgets, open windows with position and size, plus theme, pineapple pattern and view. After signing in on another computer the desktop looks the same. Changes are saved shortly after you make them; there is nothing to press. Every account has its own desktop.

!!! note "New device"
    On a freshly set up NAS the desktop opens the [Initial setup](ersteinrichtung.md) window by itself until the setup is finished or put off for later.
