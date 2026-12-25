#!/bin/sh
# Builds dist/nasmelder_<version>_<arch>.deb with dpkg-deb from the finished
# binary (run "make" first). No root needed.
set -eu
umask 022
cd "$(dirname "$0")/.."
VERSION="${VERSION:-$(sed -n 's/^var version = "\(.*\)"/\1/p' cmd/nasmelder/main.go)}"
ARCH="${ARCH:-amd64}"
BIN="${BIN:-build/nasmelder}"
[ -x "$BIN" ] || { echo "$BIN missing - run make first" >&2; exit 1; }

STAGE="build/deb/nasmelder_${VERSION}_${ARCH}"
rm -rf "$STAGE"
install -d "$STAGE/DEBIAN" "$STAGE/usr/bin" \
    "$STAGE/usr/lib/systemd/system" "$STAGE/usr/share/doc/nasmelder"
install -d -m 0750 "$STAGE/etc/nasmelder"

install -m 0755 "$BIN" "$STAGE/usr/bin/nasmelder"
install -D -m 0755 packaging/kopia-run "$STAGE/usr/lib/nasmelder/kopia-run"
install -D -m 0755 packaging/kopia-sizes "$STAGE/usr/lib/nasmelder/kopia-sizes"
# old names: units on the devices call them; they stay as links (see research/englisch-umbenennen.md)
ln -s kopia-run "$STAGE/usr/lib/nasmelder/kopia-lauf"
ln -s kopia-sizes "$STAGE/usr/lib/nasmelder/kopia-groessen"
install -m 0755 packaging/startmarke "$STAGE/usr/lib/nasmelder/startmarke"
install -D -m 0755 packaging/ananas-backup "$STAGE/usr/sbin/ananas-backup"
ln -s ananas-backup "$STAGE/usr/sbin/ananas-sicherung"
install -m 0755 packaging/ananas-restore-test "$STAGE/usr/sbin/ananas-restore-test"
install -D -m 0755 packaging/ananas-app-dump "$STAGE/usr/lib/ananas/ananas-app-dump"
install -D -m 0755 packaging/ananas-cloud-backup "$STAGE/usr/lib/ananas/ananas-cloud-backup"
install -m 0644 packaging/ananas-restore-test.service packaging/ananas-restore-test.timer "$STAGE/usr/lib/systemd/system/"
install -m 0644 packaging/nasmelder-startmarke.service "$STAGE/usr/lib/systemd/system/"
install -m 0640 internal/config/example.toml "$STAGE/etc/nasmelder/config.toml"
install -m 0644 packaging/nasmelder.service "$STAGE/usr/lib/systemd/system/"
install -m 0644 internal/config/example.toml "$STAGE/usr/share/doc/nasmelder/config.example.toml"
install -m 0644 README.md THIRD_PARTY.md "$STAGE/usr/share/doc/nasmelder/"
install -m 0644 packaging/debian/copyright "$STAGE/usr/share/doc/nasmelder/copyright"
gzip -9n < packaging/debian/changelog > "$STAGE/usr/share/doc/nasmelder/changelog.gz"
chmod 0644 "$STAGE/usr/share/doc/nasmelder/changelog.gz"

SIZE=$(du -sk "$STAGE" | cut -f1)
sed -e "s/@VERSION@/$VERSION/" -e "s/@ARCH@/$ARCH/" -e "s/@SIZE@/$SIZE/" \
    packaging/debian/control.in > "$STAGE/DEBIAN/control"
install -m 0644 packaging/debian/conffiles "$STAGE/DEBIAN/conffiles"
install -m 0755 packaging/debian/postinst packaging/debian/prerm packaging/debian/postrm "$STAGE/DEBIAN/"

mkdir -p dist
dpkg-deb --root-owner-group --build -Zxz "$STAGE" "dist/nasmelder_${VERSION}_${ARCH}.deb"
echo "built: dist/nasmelder_${VERSION}_${ARCH}.deb"
