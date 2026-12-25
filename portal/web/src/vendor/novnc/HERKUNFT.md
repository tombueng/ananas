# noVNC 1.6.0 (Kern) für die VM-Bildschirmkonsole

- Quelle: Ubuntu-Paket `novnc` 1:1.6.0-2 (Archiv „resolute/universe“), SHA-256
  `743733315653ef290ff4a82800caa8d52d01ff817232c05749bbb8a7f2d39e81` (gegen den signierten Paketindex geprüft).
- Übernommen: `core/` (MPL-2.0, `core/des.js` BSD-2-Clause) und `vendor/pako/` (MIT, zlib-Teil Zlib), unverändert.
- Lizenzen: siehe `COPYRIGHT` (Debian-Copyright-Datei des Pakets).
- Eingebunden nur von `components/VncBildschirm.svelte` über `import()`, also als eigener Teil, der erst beim Öffnen der Konsole geladen wird.
