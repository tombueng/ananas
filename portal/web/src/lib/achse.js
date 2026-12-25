// Round tick values for a chart axis from 0 to at least max.
export function teilung(max, anzahl = 4, basis = 10) {
  if (!(max > 0)) return { hoch: 1, werte: [0, 0.5, 1] };
  const roh = max / anzahl;
  // binary quantities (memory) read better in steps of powers of two
  const groesse = basis === 1024 ? 1024 ** Math.floor(Math.log(roh) / Math.log(1024)) : 10 ** Math.floor(Math.log10(roh));
  const faktoren = basis === 1024 ? [1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 1024] : [1, 2, 2.5, 5, 10];
  const schritt = (faktoren.find((f) => f * groesse >= roh) ?? faktoren.at(-1)) * groesse;
  const n = Math.max(1, Math.ceil(max / schritt - 1e-9));
  return { hoch: n * schritt, werte: Array.from({ length: n + 1 }, (_, i) => i * schritt) };
}

// next index for the arrow keys; null = key not handled
export function taste(key, i, n) {
  if (!n) return null;
  if (key === 'ArrowLeft') return i < 0 ? n - 1 : Math.max(0, i - 1);
  if (key === 'ArrowRight') return i < 0 ? 0 : Math.min(n - 1, i + 1);
  if (key === 'Home') return 0;
  if (key === 'End') return n - 1;
  if (key === 'PageUp') return Math.max(0, (i < 0 ? n - 1 : i) - Math.ceil(n / 10));
  if (key === 'PageDown') return Math.min(n - 1, Math.max(0, i) + Math.ceil(n / 10));
  if (key === 'Escape') return -1;
  return null;
}
