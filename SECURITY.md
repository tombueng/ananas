# Security

AnaNAS manages a whole machine, so security reports are important.

## Reporting a vulnerability

Please do not open a public issue. Use GitHub's private vulnerability reporting for this repository (Security tab, "Report a vulnerability"). Include what you found, how to reproduce it and which version you used. You will get an answer as soon as possible; fixes are published together with a note in the release.

## Design in short

- The web process runs unprivileged. Privileged work is done by a separate root helper that accepts only a fixed list of operations over a Unix socket and checks every argument.
- Every file operation in the file manager runs with the Linux identity of the signed-in user.
- Sign-in with password and optional second factor, passkeys, trusted devices, per-user and per-app rules about where a sign-in is valid.
- Changes to the system are logged and, where possible, preceded by a backup of the file they change.

More in [portal/docs/architecture/security.md](portal/docs/architecture/security.md).

## Operating it safely

- Do not expose the portal directly to the internet. Reach it from the home network or through a VPN; if you publish apps, use the built-in gateway with access rules and two-factor sign-in.
- Install updates regularly and keep a tested backup (see the install guide).
- The portal is experimental software. Treat it accordingly.
