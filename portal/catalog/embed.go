// Package katalog holds the app catalogue templates: one folder per app
// with meta.toml (description, ports, generated settings) and compose.yaml.
// The .deb installs the same files to /usr/share/nasportal/katalog; the
// embedded copy is the fallback (and is used in mock mode).
package catalog

import "embed"

//go:embed */meta.toml */compose.yaml */icon.svg
var Files embed.FS
