# Appearance

![Appearance](../bilder/en/dark/appearance.webp)

Choose the colours of the portal, the pattern on the desktop and whether you work with the desktop or the classic view. You reach this page from the account menu, by right-clicking the desktop, or through search (`Ctrl` + `K`, *Appearance*).

## Themes

There are 20 themes, ten dark and ten light. Each card shows a small desktop in the theme's colours; a click switches at once.

| Dark | Light |
|---|---|
| AnaNAS Night | AnaNAS Day |
| Graphite | Aluminium |
| Midnight | Fjord |
| Forest | Meadow |
| Ember | Sandstone |
| Plum | Lavender |
| Ocean | Arctic |
| Espresso | Paper |
| High contrast dark | High contrast light |
| Dusk | Rosé |

**AnaNAS Day** and **AnaNAS Night** are the portal's own colours (gold, blue, anthracite). The two **High contrast** themes use only black, white and one strong accent colour, for poor light or weak eyes.

## Follow the system

**Follow the system** uses AnaNAS Day by day and AnaNAS Night as soon as your computer or phone is in dark mode. When the operating system switches, the portal follows at once without reloading. This is the default.

## Contrast

Every theme is checked for legibility (WCAG AA): text has a contrast ratio of at least 4.5 : 1 against its background, borders of input fields and the keyboard focus ring at least 3 : 1. The check runs before every build of the portal; a theme that fails it never gets into the portal. Lights and states are never shown by colour alone, always also as text.

## Pineapple pattern

**Pineapple pattern on the desktop** lays a fine diamond lattice like a pineapple's skin over the background, strongest at the top left. Switched off, a calm gradient remains.

## Layout

- **Desktop with windows:** taskbar, windows and widgets (see [Desktop](desktop.md)). Only on screens from 1024 pixels wide with a mouse.
- **Classic (one page at a time):** the rail on the left, one page at a time.

## Where the choice applies

Theme, pattern and layout belong to your account and are stored on the NAS together with the layout of your desktop. On another computer the portal therefore looks the same after signing in. Other users keep their own choice.

### Also in Immich, Arcane and the file manager

If the admin has set up the AnaNAS style for third-party apps, **Immich**, **Arcane** and the **file manager** take on the colours of the chosen theme. The portal stores the theme in the browser for this, and the NAS hands these apps a matching stylesheet.

- Only colours change. Layout, logos and licence notices of the apps stay as they are.
- Light or dark is still decided by the app itself through its own setting. The chosen theme colours the matching variant; for the other one the app uses AnaNAS Day or AnaNAS Night.
- This only works when you open the app under the same name as the portal, for example both under `nas1` and not one of them by IP address.
- After a theme change, an app that is already open shows the new colours once you reload it.

Other apps (Paperless, Home Assistant, Cockpit …) keep their own colours.
