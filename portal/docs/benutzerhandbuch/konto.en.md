# Sign-in and security

![Sign-in and security](../bilder/en/dark/account.webp)

Here you set how you sign in to the portal. Open the page from the account menu at the top right (circle with your initial) or under *Users and access*.

## Setting up two-factor sign-in

With two-factor sign-in a stolen password is no longer enough: after the password the portal asks for a six-digit code from an authenticator app on your phone (for example Aegis, 2FAS, Google or Microsoft Authenticator).

1. Press **Set up**.
2. Add a new account in the app and scan the QR code. If that does not work, type in the *secret*.
3. Enter the code the app shows now and press **Confirm and switch on**. This must happen within ten minutes.
4. Ten **recovery codes** appear. They are visible only this once. **Copy**, **Save as file** or **Print** them, keep them away from the phone, tick *I have stored the codes safely* and press **Done**.

## Signing in with a code

After user name and password the sign-in page asks for the **Code**. It changes every 30 seconds. If your phone is gone, one of the recovery codes works instead (form `k7m2q-x9wfa`); each works once. Afterwards the portal says how many are left.

## Trusting this device

Next to the code there is the box **Trust this device for 1 year** (ticked already). If it stays ticked, this browser remembers the successful sign-in: the next sign-ins here need only user name and password, no code – for at most a year (the administrator can change the period or switch the feature off). The box is also offered when you set up two-factor sign-in. On someone else's or a shared computer, **untick** it.

The trust ends by itself when your password changes, two-factor sign-in is switched off or set up again, or your account is locked. It applies only to you: if somebody else signs in in the same browser, the portal asks them for their code. The trust belongs to the address you open the portal under (e.g. `nas1` or the IP) – under another address it asks once more.

## Trusted devices

The list **Trusted devices** shows every browser you trust: browser and system (e.g. *Firefox · Linux*), when it was last used, from which address, since when and until when it is trusted. **this device** marks the browser in front of you. **Remove** withdraws the trust from one device, **Remove all** from all of them. An open session stays; the next sign-in in that browser needs the code again.

## Switching it off

**Switch off two-factor sign-in** asks for your password and a code or recovery code. If it is required for your group, it cannot be switched off.

## Signing out everywhere else

Under **Signed-in browsers**, **Sign out everywhere else** ends all your sessions except the one in this browser, for example if you forgot to sign out on someone else's computer. The other browsers land on the sign-in page with their next action. The portal reports how many sessions it ended.

The same happens by itself when you change your password or switch two-factor sign-in on or off: this browser stays signed in, all others have to sign in again.

## When it is required

If the administrator requires two-factor sign-in for your group, the set-up opens right after your first sign-in. Only then does the portal appear.

!!! warning "Phone and codes lost"
    Then only an administrator with console access to the NAS can help: `sudo nasportal totp-reset <user>`.

## Passkeys

Besides the one-time code you can set up passkeys: keys in a laptop, phone or security key that you release with a fingerprint, PIN or touch. The portal asks for them as a second factor, and with a PIN or fingerprint you can even sign in without a password. See [Passkeys](passkeys.md).

## If something does not work

- **The code is not accepted:** Check the time on the phone; the code depends on it. Wait for the next code.
- **Phone lost:** An administrator resets two-factor sign-in. If you set up a passkey, you can get in with that too.
- **A trusted device asks for the code again:** The trust has expired or been removed. Choose *Trust this device* again.
