# Passkeys

A passkey is a key that lives in a device: in your laptop, your phone or a security key. You release it with a fingerprint, your face, a PIN or by touching it. Passkeys cannot be guessed or typed into a fake page. In the portal they work as a second factor after the password and, if the passkey checks you with a PIN or fingerprint, as a sign-in without any password.

Passkeys are only visible if your administrator has turned them on. You manage them under **Account** in the *Passkeys* section (see also [Sign-in and security](konto.md)).

## Creating a passkey

1. Open the portal at the **address** the administrator has set. Under another address (such as the IP address) the page says *Passkeys only work under …*.
2. Choose **Add passkey** and give it a **name**, for example *Laptop* or *Security key*.
3. Press **Create**. If you signed in a while ago, the portal asks for your password once.
4. Follow your browser's dialog: put your finger on the sensor, enter the PIN or touch the key.

Passkeys marked *synced* are copied to other devices by your password manager or cloud account. *with PIN/biometrics* means the passkey checks you itself; only these can replace the password.

## Signing in with a passkey

- **Without a password:** On the sign-in page choose **Sign in with passkey** and confirm in the dialog.
- **As a second factor:** Enter your password, then **Confirm with passkey**. The passkey replaces the one-time code.

## Renaming and removing passkeys

The list shows name, date added and *Last used*. **Rename** changes only the name. **Remove** asks for your password; afterwards all other sessions are signed out, only the current one stays.

!!! tip "Keep two ways open"
    Create two passkeys, or add the one-time code as well. If your only device is lost, you cannot get in otherwise. An administrator can reset it on the console.

## If something does not work

- **"Passkeys only work under …":** Open the portal at exactly that address. Passkeys are tied to the name of the site.
- **"This browser cannot do passkeys":** Use a current browser or another device.
- **"The passkey did not check you with a PIN or fingerprint":** This passkey cannot replace the password. Sign in with the password and then confirm with the passkey.
- **Removing is refused:** Your group needs a second factor. Keep at least one passkey or set up the one-time code first.
