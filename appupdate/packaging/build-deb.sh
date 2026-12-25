#!/bin/sh
# Builds dist/ananas-appupdate_<version>_<arch>.deb with dpkg-deb from the finished binary
# (run "make" first). No root needed. ARCH=amd64, armhf or arm64.
set -eu
umask 022
cd "$(dirname "$0")/.."
VERSION="${VERSION:-$(sed -n 's/^var version = "\(.*\)"/\1/p' cmd/ananas-appupdate/main.go)}"
ARCH="${ARCH:-amd64}"
BIN="${BIN:-build/ananas-appupdate-$ARCH}"
[ -x "$BIN" ] || { echo "$BIN fehlt – zuerst make" >&2; exit 1; }

STAGE="build/deb/ananas-appupdate_${VERSION}_${ARCH}"
rm -rf "$STAGE"
install -d "$STAGE/DEBIAN" "$STAGE/usr/bin" "$STAGE/usr/lib/systemd/system" "$STAGE/usr/share/doc/ananas-appupdate"
install -d -m 0750 "$STAGE/etc/ananas-appupdate"

install -m 0755 "$BIN" "$STAGE/usr/bin/ananas-appupdate"
install -m 0644 packaging/ananas-appupdate.service packaging/ananas-appupdate.timer \
    packaging/ananas-appupdate-fortsetzen.service "$STAGE/usr/lib/systemd/system/"
install -m 0640 config.example.toml "$STAGE/etc/ananas-appupdate/config.toml"
install -m 0644 config.example.toml "$STAGE/usr/share/doc/ananas-appupdate/config.example.toml"
install -m 0644 beispiel-nas1.toml README.md THIRD_PARTY.md "$STAGE/usr/share/doc/ananas-appupdate/"
install -m 0644 packaging/debian/copyright "$STAGE/usr/share/doc/ananas-appupdate/copyright"
gzip -9n < packaging/debian/changelog > "$STAGE/usr/share/doc/ananas-appupdate/changelog.gz"
chmod 0644 "$STAGE/usr/share/doc/ananas-appupdate/changelog.gz"

SIZE=$(du -sk "$STAGE" | cut -f1)
sed -e "s/@VERSION@/$VERSION/" -e "s/@ARCH@/$ARCH/" -e "s/@SIZE@/$SIZE/" \
    packaging/debian/control.in > "$STAGE/DEBIAN/control"
install -m 0644 packaging/debian/conffiles "$STAGE/DEBIAN/conffiles"
install -m 0755 packaging/debian/postinst packaging/debian/prerm packaging/debian/postrm "$STAGE/DEBIAN/"

mkdir -p dist
dpkg-deb --root-owner-group --build -Zxz "$STAGE" "dist/ananas-appupdate_${VERSION}_${ARCH}.deb"
echo "gebaut: dist/ananas-appupdate_${VERSION}_${ARCH}.deb"
