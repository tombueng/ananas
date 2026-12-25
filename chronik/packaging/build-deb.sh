#!/bin/sh
# Builds dist/ananas-chronik_<version>_<arch>.deb with dpkg-deb from the finished
# binary (run "make" first). No root needed.
set -eu
umask 022
cd "$(dirname "$0")/.."
VERSION="${VERSION:-$(sed -n 's/^var version = "\(.*\)"/\1/p' cmd/ananas-chronik/main.go)}"
ARCH="${ARCH:-amd64}"
BIN="${BIN:-build/$ARCH/ananas-chronik}"
[ -x "$BIN" ] || { echo "$BIN fehlt – zuerst make" >&2; exit 1; }
CLV=$(sed -n '1s/^ananas-chronik (\([^)]*\)).*/\1/p' packaging/debian/changelog)
[ "$CLV" = "$VERSION" ] || echo "Warnung: packaging/debian/changelog beginnt mit $CLV, gebaut wird $VERSION" >&2

STAGE="build/deb/ananas-chronik_${VERSION}_${ARCH}"
rm -rf "$STAGE"
install -d "$STAGE/DEBIAN" "$STAGE/usr/bin" "$STAGE/usr/lib/ananas-chronik" \
    "$STAGE/usr/lib/systemd/system" "$STAGE/usr/share/doc/ananas-chronik"
install -d -m 0750 "$STAGE/etc/ananas-chronik"

install -m 0755 "$BIN" "$STAGE/usr/bin/ananas-chronik"
install -m 0755 packaging/container-namen "$STAGE/usr/lib/ananas-chronik/container-namen"
install -m 0644 packaging/ananas-chronik.service packaging/ananas-chronik-container.service \
    packaging/ananas-chronik-container.timer "$STAGE/usr/lib/systemd/system/"
install -m 0640 internal/config/example.toml "$STAGE/etc/ananas-chronik/config.toml"
install -m 0644 internal/config/example.toml "$STAGE/usr/share/doc/ananas-chronik/config.example.toml"
install -m 0644 README.md THIRD_PARTY.md "$STAGE/usr/share/doc/ananas-chronik/"
install -m 0644 packaging/debian/copyright "$STAGE/usr/share/doc/ananas-chronik/copyright"
gzip -9n < packaging/debian/changelog > "$STAGE/usr/share/doc/ananas-chronik/changelog.gz"
chmod 0644 "$STAGE/usr/share/doc/ananas-chronik/changelog.gz"

SIZE=$(du -sk "$STAGE" | cut -f1)
sed -e "s/@VERSION@/$VERSION/" -e "s/@ARCH@/$ARCH/" -e "s/@SIZE@/$SIZE/" \
    packaging/debian/control.in > "$STAGE/DEBIAN/control"
install -m 0644 packaging/debian/conffiles "$STAGE/DEBIAN/conffiles"
install -m 0755 packaging/debian/postinst packaging/debian/prerm packaging/debian/postrm "$STAGE/DEBIAN/"

mkdir -p dist
dpkg-deb --root-owner-group --build -Zxz "$STAGE" "dist/ananas-chronik_${VERSION}_${ARCH}.deb"
echo "gebaut: dist/ananas-chronik_${VERSION}_${ARCH}.deb"
