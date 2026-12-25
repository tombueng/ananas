# Sign-in service

![Sign-in service](../bilder/en/dark/sign-in-service.webp)

The sign-in service is the central sign-in for the apps on the NAS. Immich, Arcane, Paperless and anything else that speaks OpenID Connect (OIDC) let the portal check password and two-factor code and receive name, email and groups of the user. Nobody then needs a separate password in the apps. What this looks like for users is described under [Signing in to other apps](anmeldung.md#signing-in-to-other-apps).

The page has two tabs: **Users** is the same management as under [Users](benutzer.md), **Apps** are the connected apps (OIDC clients).

## Who can sign in

Administrators (members of the administration groups, not locked) by the rules of each app. Per app this can be narrowed down to certain groups or single users. There is no consent page; all apps were entered by you and are trusted.

**Normal users** (ordinary accounts that are no administrators and no tenant accounts) can use an app with their NAS password too - but only when the main switch is on (`allow_standard_users` in the `[oidc]` section of the configuration file; the section *Normal users* on the **Apps** tab shows whether it is on) and only for apps that name them under *Single users* or in a ticked group. An app without such a list stays closed to them. They never get into the portal itself. Apps that name normal users carry the mark *also for normal users*. Normal users cannot set up their own one-time code yet, so an app that always asks for a code stays closed to someone who has none.

## Provider and discovery URL

At the top is the **discovery URL**, for example `https://nas.example.org:5001/.well-known/openid-configuration`, and below it the **issuer**. Most apps need only three things: this address, the client ID and, for confidential apps, the secret. **Copy** puts the address on the clipboard.

| Notice at the top | Meaning |
|---|---|
| *The sign-in service is off* | No issuer is set in the configuration. Apps can be prepared already; they work once the issuer is set and the portal restarted. |
| *The provider is not running* | The issuer is set, but the provider did not start. The reason is in the portal's log. Changes are saved and take effect after a restart. |

While the provider runs, every change to the apps takes effect at once, without a restart.

!!! note "Requirements"
    The apps fetch keys and tokens from the portal themselves over HTTPS. The issuer name therefore needs a valid certificate (see [Assistants](assistenten.md#certificates)), and the name must point to the NAS from inside the containers as well. The admin manual has the details.

## Adding an app

**New app** opens a form on the right. The portal checks the input while you type.

| Field | Note |
|---|---|
| Client ID | Entered in the app. Letters, digits, `_ . -`, up to 64 characters. Cannot be changed later. |
| Name | Shown on the sign-in page, for example *Immich*. |
| Kind of app | *Confidential* or *Public*, see below. |
| Require PKCE | The app must send a PKCE code challenge (S256). |
| Return addresses | Where the portal sends the browser back after signing in, one per line. |
| Allowed groups | Who may use the app. |
| Addresses after sign-out | Under *Advanced*, optional. |

**Create app** saves. For a confidential app the secret is shown next (see below).

### Confidential or public

- **Confidential** (recommended): the app runs on a server and can keep a secret, such as Immich, Paperless or Home Assistant. It identifies itself to the portal with client ID and secret.
- **Public:** the app cannot keep a secret because it runs on the user's side: a command-line tool, a program on a computer or phone, a development server. It gets no secret; PKCE is required instead. Leave the client secret field in the app empty; the token endpoint authentication method is `none`.

### PKCE

PKCE prevents someone from redeeming an intercepted sign-in code. The portal always checks PKCE when the app sends it; **Require PKCE** rejects apps that do not. For public apps the switch is always on. For confidential apps, switch it on if the app supports it (Paperless, for example, with `OAUTH_PKCE_ENABLED`).

### Return addresses

One address per line, exactly as the app sends it; the app usually names it in its OIDC instructions. The portal sends the browser back only to an address in this list.

- `https` is required, except in the home network: names without a dot (`nas1`), `.local`, `.fritz.box` and private IP addresses may also use `http`.
- Phone apps use their own scheme, for example `app.immich:///oauth-callback`.
- No spaces, no `#`, no address twice. The form shows errors with the line number.

### Patterns

For your own projects on changing ports or under several subdomains, an address may contain patterns. The app is then labelled *Patterns* in the list.

| Pattern | Matches |
|---|---|
| `:*` as the port | any port, for example `https://nas.example.org:*/callback` |
| `*.` at the start of the host name | subdomains; at least two labels must follow, so `*.de` is not possible |
| `/*` at the end | this path and everything below it |
| `http://localhost/…` without a port | any port on that computer |

The form rejects `*` anywhere else. Patterns are convenient but less strict: for apps in daily use, enter exact addresses.

### Allowed groups

Only members of a ticked group may use the app. If none is ticked, everybody who may sign in to the portal may. A ticked group that does not exist (any more) on the NAS is labelled *unknown group*. Someone who is refused usually sees *access denied* in the app.

## The secret

The portal shows the secret of a confidential app **only once**, right after creating it or after **Create new secret**, together with the client ID and the discovery URL. Enter it in the app straight away and confirm with **I have entered it**. For the token endpoint the app can use `client_secret_basic` or `client_secret_post`.

- It cannot be shown again later, only replaced by a new one.
- A new secret applies at once: until the app has it, the app cannot sign anybody in.
- If the secret file on the NAS is missing, the list shows *Secret missing*. Create a new secret then.

## Changing and deleting

Clicking an app opens it for editing. The list shows kind, PKCE, groups and the number of return addresses for each app; *Not active* means the running provider cannot use the app.

**Delete app** stops sign-in through this app at once; to confirm, type the client ID. The secret file is removed, a copy stays in the backup set. Extra claims that are set only in the configuration file are kept with every change.

Every change is recorded with your name in the change log.

## Who may use what

The tab **Who may use what** shows a table: accounts in the rows, apps in the columns. Each cell says *allowed*, *not allowed* or *needs code, none set up*. The column *One-time code set up* shows who already has a second factor. The table changes nothing; you set the rules per app on the **Apps** tab. Normal users are marked in the table; they get a tick only for apps that name them (and only while the main switch is on).

## Setting single users and the second factor per app

When you edit an app on the **Apps** tab, two fields come on top of the allowed groups:

1. **Single users:** sign-in names, separated by commas, who may also use the app without belonging to a group. Below the field the ordinary accounts are offered as buttons: click one to add it. This is also how you let a family member use the app.
2. **Second factor** per network (see [Sign-in and security](konto.md)):
   - *Not additionally*: the password is enough.
   - *Only when signing in from …*: the one-time code is demanded only if the sign-in comes from the ticked networks (home, tunnel, internet). Handy: no code at home, a code from the internet.
   - *Always*: the one-time code is asked for on every sign-in to this app. A "trusted browser" does not replace it here.

3. **Save.**

If someone has no one-time code yet, the matrix says so; they must set it up under *Account* first, or they cannot get into the app. When the rule changes, everyone signs in to this app again.

## If something does not work

- **The app says "access denied":** The user is neither in an allowed group nor listed under *Single users*, or the account is blocked. The *Who may use what* table shows it.
- **The code is demanded but the user has none:** Set up the one-time code under *Account*, or set the rule to *Not additionally*.
- **The app no longer accepts the secret:** After *Generate new secret* only the new one counts; enter it in the app.
- **The provider is not running (notice at the top):** The administrator sets the issuer or restarts the portal; the reasons are in the log.
