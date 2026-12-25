# nasportal

Web desktop for a Debian NAS, part of **AnaNAS**: files, shares, snapshots, storage, containers, VMs, app catalog, single sign-on, gateway, backup and monitoring in one interface. Built for small NAS devices such as the DS218+ (2-core Celeron), runs on any Debian 13 with systemd (amd64, arm64, armhf).

Web-Desktop für ein Debian-NAS, Teil von **AnaNAS**: Dateien, Freigaben, Snapshots, Speicher, Container, VMs, App-Katalog, zentrale Anmeldung, Gateway, Sicherung und Überwachung in einer Oberfläche.

- [Features](docs/features.md) · [Funktionen](docs/funktionen.md)
- [Documentation](docs/index.md) · [User manual](docs/benutzerhandbuch/index.md) · [Admin manual](docs/admin/index.md) · [Architecture](docs/architecture/overview.md)
- [Configuration](docs/reference/config.md) · [CLI](docs/reference/cli.md) · [API](docs/reference/api.md) · [Troubleshooting](docs/admin/troubleshooting.md)

Companion programs: **nasmelder** / Pulse ([README](../melder/README.md)), **ananas-chronik** ([README](../chronik/README.md)), **ananas-appupdate** ([README](../appupdate/README.md)).

## Build and try

Needs Go ≥ 1.25 and npm.

```bash
make            # build frontend and binary
make test       # tests
make debs       # Debian packages
make mock       # demo mode with invented data: https://localhost:5001, sign in with admin / admin
```

## Install

```bash
sudo apt install ./nasportal_<version>_<arch>.deb
```

Then open `https://<nas>:5001`; the first start runs the setup wizard.

## Design

The web process runs unprivileged; a root helper with a fixed whitelist of operations does privileged work over a Unix socket. The frontend (Svelte) is below 300 KB compressed, the service uses about 15 MB RAM. Identifiers (API paths, JSON fields, configuration keys, commands) are English; user interface texts are German and English.

## License

GPL-3.0-or-later, see [LICENSE](LICENSE). Third-party licenses: [THIRD_PARTY.md](THIRD_PARTY.md).
