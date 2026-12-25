# Contributing

Thank you for helping. The most valuable contributions right now:

1. **Test on your hardware** and report what works and what does not (use the issue templates).
2. **Send in hardware data** with `tools/hardware-report.sh` (see [HARDWARE.md](HARDWARE.md)).
3. **Translate** the interface (German and English exist; the texts live in `portal/web/src/lib/`).
4. **Improve the documentation** and screenshots (`portal/docs/`, generated pictures: `portal/tools/screenshots/`).
5. **Fix bugs and add features** (Go backend, Svelte frontend).

## Ground rules

- Be kind and constructive. Disagree about code, not about people.
- Open an issue before a large change so that the direction can be agreed first.
- Keep a change focused: one topic per pull request, with tests where the code can be tested.
- Comments explain *why*, not *what*. No history, no dates, no personal or device-specific data.
- Never include real host names, addresses, user names, keys, passwords or e-mail addresses in code, tests, documentation or screenshots. Use placeholders such as `nas1`, `alice` and `example.org`.
- User-visible texts exist in German and English; add both.
- Identifiers (API paths, JSON fields, configuration keys, commands) are English.

## Development

Needs Go 1.25 or newer and Node.js with npm.

```bash
cd portal
make            # frontend and binary
make test       # go vet and go test
make mock       # demo mode on https://localhost:5001 (admin / admin), invented data
```

`melder`, `chronik` and `appupdate` build with `make` and test with `go test ./...` in their directories. The demo mode needs no root rights and does not touch the system it runs on.

## Pull requests

- Run the tests of the programs you changed.
- Describe what changes for the user and how you tested it (device, Debian version).
- By submitting a contribution you agree that it is licensed under GPL-3.0-or-later, the license of the project, and that you have the right to submit it.
