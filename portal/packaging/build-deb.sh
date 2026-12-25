#!/bin/sh
# Builds dist/nasportal_<version>_<arch>.deb with dpkg-deb from an
# already built binary (run `make` first). No root needed.
set -eu
umask 022
cd "$(dirname "$0")/.."
VERSION="${VERSION:-$(sed -n 's/^var version = "\(.*\)"/\1/p' cmd/nasportal/main.go)}"
ARCH="${ARCH:-amd64}"
BIN="${BIN:-build/nasportal}"
[ -x "$BIN" ] || { echo "missing $BIN – run make first" >&2; exit 1; }

STAGE="build/deb/nasportal_${VERSION}_${ARCH}"
rm -rf "$STAGE"
install -d "$STAGE/DEBIAN" "$STAGE/usr/bin" "$STAGE/etc/nasportal" \
    "$STAGE/usr/lib/systemd/system" "$STAGE/usr/share/doc/nasportal"

install -m 0755 "$BIN" "$STAGE/usr/bin/nasportal"
install -m 0640 internal/config/config.example.toml "$STAGE/etc/nasportal/config.toml"
install -m 0644 packaging/nasportal.service packaging/nasportal-helper.service "$STAGE/usr/lib/systemd/system/"
install -d "$STAGE/usr/lib/tmpfiles.d"
install -m 0644 packaging/nasportal.tmpfiles "$STAGE/usr/lib/tmpfiles.d/nasportal.conf"
install -m 0644 internal/config/config.example.toml README.md THIRD_PARTY.md "$STAGE/usr/share/doc/nasportal/"
cp -r docs "$STAGE/usr/share/doc/nasportal/docs"
install -m 0644 LICENSE "$STAGE/usr/share/doc/nasportal/copyright"
CLV=$(sed -n '1s/^nasportal (\([^)]*\)).*/\1/p' packaging/debian/changelog)
[ "$CLV" = "$VERSION" ] || echo "warning: packaging/debian/changelog starts with $CLV, building $VERSION" >&2
gzip -9n -c packaging/debian/changelog > "$STAGE/usr/share/doc/nasportal/changelog.Debian.gz"
# app catalogue templates (katalog.dir); the binary carries the same files as fallback
for d in catalog/*/; do
    id=$(basename "$d")
    install -d "$STAGE/usr/share/nasportal/catalog/$id"
    install -m 0644 "$d/meta.toml" "$d/compose.yaml" "$STAGE/usr/share/nasportal/catalog/$id/"
    [ -f "$d/icon.svg" ] && install -m 0644 "$d/icon.svg" "$STAGE/usr/share/nasportal/catalog/$id/"
done

SIZE=$(du -sk "$STAGE" | cut -f1)
sed -e "s/@VERSION@/$VERSION/" -e "s/@ARCH@/$ARCH/" -e "s/@SIZE@/$SIZE/" \
    packaging/debian/control.in > "$STAGE/DEBIAN/control"
install -m 0644 packaging/debian/conffiles "$STAGE/DEBIAN/conffiles"
install -m 0755 packaging/debian/postinst packaging/debian/prerm packaging/debian/postrm "$STAGE/DEBIAN/"

mkdir -p dist
dpkg-deb --root-owner-group --build -Zxz "$STAGE" "dist/nasportal_${VERSION}_${ARCH}.deb"
echo "built dist/nasportal_${VERSION}_${ARCH}.deb"
