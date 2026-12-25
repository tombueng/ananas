# Tenants

![Tenants](../bilder/en/dark/tenants.webp)

A **tenant** is a closed area on the device for a family, a club or a small business: own users, an own folder, own limits. The feature is **off** by default; the main administrator switches it on in the configuration (`[tenants] enabled = true`). Without the switch the pages of this chapter do not exist.

This chapter has two parts: one for the **main administration** (device administrator) and one for **tenant administrators and users**.

## For the main administration

The **Tenants** app (area *Access*) lists all tenants with their users, limits and state.

- **New tenant** creates the name, limits and, if you like, the first administrator. The device makes the group `t-<id>`, the folder `<base>/<id>` and Linux accounts of the form `<id>.<name>` with no shell, no sudo and no Samba access.
- **Enter** puts you into the tenant. You then see exactly what its administrator sees and act as that administrator. A banner at the top reminds you and leads back with **Back to the device**. Everything you do there is written to the change log with your name and the tenant. You do not get at the **files** of a tenant this way: they are only reachable with the tenant's own accounts.
- **Disable** ends all sessions of the tenant and blocks new sign-ins. Accounts and data stay.
- **Delete** only works without users. The folder with the data stays where it is.

### Disk limits

The “Disk (GB)” limit of a tenant is only stored at first. It **only holds** once btrfs quotas are switched on for the volume – and they are not by default. The **Disk limits (quotas)** section on the tenants page shows a plan:

- which command runs (`btrfs quota enable -- /volume1`),
- that the file system then counts the space of every subvolume (a rescan), which on a small device can load the disk for minutes up to hours,
- how to undo it (`btrfs quota disable`; this drops **all** limits of the file system, also those of shares and home folders).

Nothing happens without your confirmation. Afterwards the device sets the limits of all tenants. For each tenant you see **used / limit / percent**; from 90 % it says “almost full”. While quotas are off every limit says honestly: *not enforced*. **Apply stored limits** repeats the step, for example after you changed a limit.

### Activity

Below the tenants, **Activity in tenants** shows who changed what and when – for all tenants or one, with filters for person, kind and time. It is an extract of the change log; passwords and other secrets are never recorded.

### Signing in to apps (OpenID)

Tenant accounts can only sign in to apps that name their tenant explicitly (`allowed_tenants` on the app's entry in the sign-in service). Such apps receive `tenant`, `tenant_role` (`admin` or `user`) and `permissions` plus the group `t-<id>`. Device administrators and members of other tenants do not get in. Details: Admin manual, *Tenants*.

### What a tenant does not have

No Samba and no SFTP account, no passkeys and no trusted devices (the one-time code works), no shares of its own, no time travel. Apps cannot be installed for tenants.

## For tenant administrators

You sign in with your account `<tenant>.<name>` and see your own tenant only. In the **My users** app the top shows how much storage your tenant uses and which limit applies. Below it you choose:

### Users

Here you add people, change roles and permissions, set passwords, disable accounts and delete them. Permissions per user: **Websites**, **Files**, **Apps** and **Users**; administrators have all of them. You cannot disable, delete or demote yourself.

If someone lost the phone with the authenticator, open their entry and choose **Reset second factor**. The person is signed out and can set up the one-time code again. You reset your own factor under *My password* / *Two-factor login*, not here.

### Activity

The **Activity** tab shows who did what in your tenant and when: users created, websites changed, files uploaded or deleted. You can filter by person, kind and period. When the main administration acts in your tenant, the entry says “Device administration” instead of a name.

### Apps

The **Apps** tab shows the short list of apps that are allowed for tenants (only apps without special rights on the device). They are not installed here; the list shows the allowed apps and your limits for apps and memory.

## For all tenant users

### Files

The **Files** app shows you **My area** only, the folder of your tenant (needs the permission *Files*). You can create folders, upload, download, rename, move and delete. There is no recycle bin here: **deleting is final** and asks first. The top shows how full the storage of your tenant is. When it is full no more files can be written; the message then reads “No space left”.

### Password and second factor

Under **My users** you change your own password and set up two-factor login with a one-time code. Changing the password signs you out on other devices.
