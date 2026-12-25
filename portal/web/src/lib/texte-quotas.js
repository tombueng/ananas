// Texts of the btrfs quota panel (Storage page). English is the base
// language, German the translation. tq('key', {n}) like t().
import { i18n } from './i18n.svelte.js';

const en = {
  'q.title': 'Quotas per share',
  'q.intro': 'Limits for shares that are their own btrfs subvolume (qgroups). The portal shows usage and limit and warns at a threshold (default 90 %). Nothing is switched on by itself.',
  'q.user.note': 'There are no quotas per user: btrfs counts per subvolume, not per file owner. A per-user limit is only possible for a home folder that is its own subvolume; those are listed below the shares.',
  'q.homes.none': 'No home folder is its own subvolume ({t} home folders), so no quota per user is possible. Converting a folder into a subvolume is not done by the portal.',
  'q.homes.some': '{s} of {t} home folders are their own subvolume; only these are listed.',
  'q.off': 'Quotas are off on {m}.',
  'q.off.d': 'Without quotas btrfs does not count usage per subvolume, so no limit can be set.',
  'q.enable': 'Switch on quotas…',
  'q.enable.title': 'Switch on quotas on {m}?',
  'q.enable.detail': 'btrfs starts counting usage per subvolume and runs a rescan of the whole file system. That reads a lot of metadata, can load the disk for minutes up to hours on a large volume, and later writes and snapshot deletions cost a bit more I/O. Quotas stay on until switched off by hand (btrfs quota disable {m}). The numbers are incomplete until the rescan has finished.',
  'q.enable.go': 'Switch on quotas',
  'q.enabled': 'Quotas are on for {m}.',
  'q.rescan': 'Rescan running: numbers are incomplete for now.',
  'q.col.name': 'Share',
  'q.col.used': 'Used',
  'q.col.limit': 'Limit',
  'q.col.share': 'Share of limit',
  'q.nolimit': 'no limit',
  'q.kind.home': 'home folder',
  'q.state.ok': 'ok',
  'q.state.warn': 'near limit',
  'q.state.full': 'full',
  'q.state.nolimit': 'counted',
  'q.state.unavailable': 'not available',
  'q.reason.not_btrfs': 'Not on btrfs: quotas are not possible here.',
  'q.reason.not_subvolume': 'Share is not a subvolume: no limit possible. The portal does not convert folders.',
  'q.reason.quota_disabled': 'Switch on quotas first.',
  'q.reason.no_data': 'No numbers yet (rescan?).',
  'q.set': 'Set limit…',
  'q.change': 'Change limit…',
  'q.remove': 'Remove limit',
  'q.remove.q': 'Remove the limit of “{n}”?',
  'q.remove.d': 'The folder can then grow without a limit. Usage is still counted.',
  'q.removed': 'Limit of “{n}” removed.',
  'q.saved': 'Limit of “{n}” set.',
  'q.dialog.title': 'Limit for “{n}”',
  'q.dialog.d': 'Writes fail with “disk quota exceeded” when the limit is reached. Currently used: {u}.',
  'q.size': 'Limit',
  'q.size.h': 'Number with GB or TB, for example 500 GB or 1.5 TB (1024-based, like btrfs). At least 1 GB.',
  'q.warn': 'Warn at (%)',
  'q.warn.h': '1 to 99; empty uses the default ({d} %).',
  'q.below': 'The limit is below the current usage: the folder is full at once and nothing can be written.',
  'q.cancel': 'Cancel',
  'q.save': 'Set limit',
  'q.status.file': 'Pulse reads the status file for warnings; see the admin manual.',
  'q.empty': 'No shares or home subvolumes found.',
  'q.error': 'Quota status could not be read.',
};

const de = {
  'q.title': 'Quoten je Freigabe',
  'q.intro': 'Limits für Freigaben, die ein eigenes Btrfs-Subvolume sind (Qgroups). Das Portal zeigt Belegung und Limit und warnt ab einer Schwelle (Standard 90 %). Nichts wird von selbst eingeschaltet.',
  'q.user.note': 'Quoten je Benutzer gibt es nicht: Btrfs zählt je Subvolume, nicht je Dateibesitzer. Ein Limit je Benutzer ist nur für einen Home-Ordner möglich, der ein eigenes Subvolume ist; diese stehen unter den Freigaben.',
  'q.homes.none': 'Kein Home-Ordner ist ein eigenes Subvolume ({t} Home-Ordner), deshalb ist keine Quote je Benutzer möglich. Das Portal wandelt keinen Ordner in ein Subvolume um.',
  'q.homes.some': '{s} von {t} Home-Ordnern sind ein eigenes Subvolume; nur diese werden angezeigt.',
  'q.off': 'Quoten sind auf {m} aus.',
  'q.off.d': 'Ohne Quoten zählt Btrfs die Belegung nicht je Subvolume, deshalb lässt sich kein Limit setzen.',
  'q.enable': 'Quoten einschalten …',
  'q.enable.title': 'Quoten auf {m} einschalten?',
  'q.enable.detail': 'Btrfs beginnt, die Belegung je Subvolume zu zählen, und liest dazu das ganze Dateisystem neu ein (Rescan). Das liest viele Metadaten und kann bei einem großen Volume Minuten bis Stunden Last auf den Platten erzeugen; danach kosten Schreibvorgänge und das Löschen von Snapshots etwas mehr I/O. Die Quoten bleiben an, bis sie von Hand ausgeschaltet werden (btrfs quota disable {m}). Bis der Rescan fertig ist, sind die Zahlen unvollständig.',
  'q.enable.go': 'Quoten einschalten',
  'q.enabled': 'Quoten sind für {m} eingeschaltet.',
  'q.rescan': 'Rescan läuft: die Zahlen sind vorerst unvollständig.',
  'q.col.name': 'Freigabe',
  'q.col.used': 'Belegt',
  'q.col.limit': 'Limit',
  'q.col.share': 'Anteil am Limit',
  'q.nolimit': 'kein Limit',
  'q.kind.home': 'Home-Ordner',
  'q.state.ok': 'in Ordnung',
  'q.state.warn': 'fast voll',
  'q.state.full': 'voll',
  'q.state.nolimit': 'gezählt',
  'q.state.unavailable': 'nicht verfügbar',
  'q.reason.not_btrfs': 'Nicht auf Btrfs: Quoten sind hier nicht möglich.',
  'q.reason.not_subvolume': 'Freigabe ist kein Subvolume: kein Limit möglich. Das Portal wandelt keine Ordner um.',
  'q.reason.quota_disabled': 'Zuerst Quoten einschalten.',
  'q.reason.no_data': 'Noch keine Zahlen (Rescan?).',
  'q.set': 'Limit setzen …',
  'q.change': 'Limit ändern …',
  'q.remove': 'Limit entfernen',
  'q.remove.q': 'Limit von „{n}“ entfernen?',
  'q.remove.d': 'Der Ordner darf danach ohne Grenze wachsen. Die Belegung wird weiter gezählt.',
  'q.removed': 'Limit von „{n}“ entfernt.',
  'q.saved': 'Limit von „{n}“ gesetzt.',
  'q.dialog.title': 'Limit für „{n}“',
  'q.dialog.d': 'Beim Erreichen des Limits schlagen Schreibvorgänge mit „Disk quota exceeded“ fehl. Aktuell belegt: {u}.',
  'q.size': 'Limit',
  'q.size.h': 'Zahl mit GB oder TB, zum Beispiel 500 GB oder 1,5 TB (1024er-Stufen wie bei Btrfs). Mindestens 1 GB.',
  'q.warn': 'Warnen ab (%)',
  'q.warn.h': '1 bis 99; leer nimmt den Standard ({d} %).',
  'q.below': 'Das Limit liegt unter der aktuellen Belegung: der Ordner ist sofort voll und nichts kann mehr geschrieben werden.',
  'q.cancel': 'Abbrechen',
  'q.save': 'Limit setzen',
  'q.status.file': 'Pulse liest die Statusdatei für Warnungen; siehe Admin-Handbuch.',
  'q.empty': 'Keine Freigaben oder Home-Subvolumes gefunden.',
  'q.error': 'Der Quotenstatus ließ sich nicht lesen.',
};

export function tq(key, params) {
  let s = (i18n.lang === 'de' ? de[key] : en[key]) ?? en[key] ?? key;
  if (params) s = s.replace(/\{(\w+)\}/g, (m, k) => (params[k] !== undefined ? String(params[k]) : m));
  return s;
}

// "1,5 TB" / "500" -> bytes (GB/TB are 1024-based), NaN when invalid
export function parseQuotaSize(s) {
  const m = /^(\d+(?:[.,]\d{1,3})?)\s*(GB|GIB|G|TB|TIB|T)?$/.exec(String(s).trim().toUpperCase());
  if (!m) return NaN;
  const f = parseFloat(m[1].replace(',', '.'));
  const v = f * (m[2]?.startsWith('T') ? 2 ** 40 : 2 ** 30);
  return v >= 2 ** 30 && v <= 2 ** 50 ? v : NaN;
}
