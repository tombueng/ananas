<script>
  // File explorer: browse and manage shared folders with the logged-in user's own rights.
  // The location is the query ?path=<share>/<folder>.
  import { getContext, onMount, tick, untrack } from 'svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import Loading from '../components/Loading.svelte';
  import ErrorState from '../components/ErrorState.svelte';
  import Eintraege from '../components/explorer/Eintraege.svelte';
  import Menue from '../components/explorer/Menue.svelte';
  import Betrachter from '../components/explorer/Betrachter.svelte';
  import Zielwahl from '../components/explorer/Zielwahl.svelte';
  import Frage from '../components/explorer/Frage.svelte';
  import Uebertragungen from '../components/explorer/Uebertragungen.svelte';
  import { sym, symbolFuer } from '../components/explorer/symbole.js';
  import { api } from '../lib/api.js';
  import { confirm } from '../lib/confirm.svelte.js';
  import { toast } from '../lib/state.svelte.js';
  import { locale } from '../lib/i18n.svelte.js';
  import { bytes } from '../lib/format.js';
  import { useRouter, navigate, qget } from '../lib/router.svelte.js';
  import { tx, fehlerText } from '../lib/texte-explorer.js';
  import { inTenant } from '../lib/tenant.svelte.js';
  import { tt } from '../lib/texte-tenants.js';
  import TenantUsage from '../components/TenantUsage.svelte';
  import {
    join, eltern, basis, art, vorschaubar, dateiUrl, zipUrl, listeUrl, sucheUrl, herunterladen, exIn, exOut,
    hoch as uploads, einreihen, hochladenEinrichten, ausAblage,
  } from '../lib/explorer.svelte.js';

  const router = useRouter();
  // in a desktop window the window gives the height; on the classic page the viewport
  const imFenster = !!getContext('fenster-router');
  // a tenant account has one root, "mine": its own tenant folder ("My area")
  const anzeige = (name) => (inTenant() && name === 'mine' ? tt('files.mine') : name);
  const voll = $derived(qget(router.query, 'path', 'pfad') || '');
  const freigabe = $derived(voll.split('/')[0] || '');
  const pfad = $derived(voll.includes('/') ? voll.slice(voll.indexOf('/') + 1).replace(/\/+$/, '') : '');

  let wurzel = $state();
  let freigaben = $state.raw(null);
  let freigabenFehler = $state(null);
  let daten = $state.raw(null);
  let fehler = $state(null);
  let laedt = $state(false);
  const gemerkt = (k, d) => {
    try {
      return localStorage.getItem('ananas.explorer.' + k) || d;
    } catch {
      return d;
    }
  };
  const merken = (k, v) => {
    try {
      localStorage.setItem('ananas.explorer.' + k, v);
    } catch {}
  };
  let modus = $state(gemerkt('modus', 'liste'));
  let versteckte = $state(gemerkt('versteckte', '') === '1');
  let sortierung = $state({ feld: 'name', ab: false });
  let filter = $state('');
  let suche = $state(null); // {text, treffer, abgebrochen, laeuft}
  const auswahl = new SvelteSet();
  let fokus = $state('');
  let umbenennen = $state('');
  let ablage = $state(null); // {freigabe, pfade, ausschneiden}
  let menue = $state(null);
  let vorschau = $state({ open: false, liste: [], index: 0 });
  let ziel = $state({ open: false, kopieren: false, pfade: [], quelle: '' });
  let frage = $state(null);
  let dateiwahl = $state();
  let nachLaden = null; // {fokus, umbenennen}
  let ueberHaupt = $state(false);

  const nurFreigaben = $derived((freigaben || []).filter((x) => !x.local_only));
  const nurOrte = $derived((freigaben || []).filter((x) => x.local_only));
  const fInfo = $derived(freigaben?.find((x) => x.name === freigabe) || null);
  const papierkorb = $derived(daten?.papierkorb || '');
  const imPapierkorb = $derived(!!papierkorb && (pfad === papierkorb || pfad.startsWith(papierkorb + '/')));
  const schreibbar = $derived(suche ? true : !!daten?.schreibbar);

  // ---------------------------------------------------------- location
  function gehe(v) {
    navigate(router.path + (v ? '?' + new URLSearchParams({ path: v }) : ''), { replace: true });
  }
  const oeffneOrdner = (f, p) => gehe(f ? join(f, p) : '');

  let verlauf = $state([]);
  let vpos = $state(-1);
  let springen = false;
  $effect(() => {
    const v = voll;
    untrack(() => {
      if (springen) {
        springen = false;
        return;
      }
      if (verlauf[vpos] === v) return;
      verlauf = [...verlauf.slice(0, vpos + 1), v].slice(-60);
      vpos = verlauf.length - 1;
    });
  });
  function zurueck() {
    if (vpos <= 0) return;
    vpos--;
    if (verlauf[vpos] !== voll) springen = true;
    gehe(verlauf[vpos]);
  }
  function vor() {
    if (vpos >= verlauf.length - 1) return;
    vpos++;
    if (verlauf[vpos] !== voll) springen = true;
    gehe(verlauf[vpos]);
  }
  function hochGehen() {
    if (suche) return sucheSchliessen();
    if (!freigabe) return;
    nachLaden = { fokus: pfad || null };
    if (!pfad) gehe('');
    else oeffneOrdner(freigabe, eltern(pfad));
  }

  // ---------------------------------------------------------- loading
  async function freigabenLaden() {
    try {
      const d = exIn(await api('/api/explorer/shares'));
      freigaben = d.freigaben;
      freigabenFehler = null;
      // a tenant has exactly one root: open it right away
      if (inTenant() && freigaben.length === 1 && !freigabe) oeffneOrdner(freigaben[0].name, '');
    } catch (e) {
      freigabenFehler = e;
    }
  }

  let ladeNr = 0;
  async function laden() {
    const f = freigabe;
    const p = pfad;
    if (!f) {
      daten = null;
      fehler = null;
      return;
    }
    const nr = ++ladeNr;
    laedt = true;
    try {
      const d = exIn(await api(listeUrl(f, p)));
      if (nr !== ladeNr) return;
      daten = d;
      fehler = null;
      const da = new Set(d.eintraege.map((e) => join(p, e.name)));
      for (const x of [...auswahl]) if (!da.has(x)) auswahl.delete(x);
      if (nachLaden) {
        const n = nachLaden;
        nachLaden = null;
        if (n.fokus && da.has(n.fokus)) {
          auswahl.clear();
          auswahl.add(n.fokus);
          fokus = n.fokus;
          if (n.umbenennen) umbenennen = n.fokus;
        }
        await tick();
        if (!n.umbenennen) wurzel?.querySelector('.eintraege')?.focus({ preventScroll: true });
      }
    } catch (e) {
      if (nr === ladeNr) {
        fehler = e;
        daten = null;
      }
    } finally {
      if (nr === ladeNr) laedt = false;
    }
  }
  $effect(() => {
    freigabe;
    pfad;
    untrack(() => {
      auswahl.clear();
      fokus = '';
      filter = '';
      suche = null;
      umbenennen = '';
      daten = null;
      laden();
    });
  });

  let bald = 0;
  function nachladenBald() {
    clearTimeout(bald);
    bald = setTimeout(() => (suche ? suchen() : laden()), 250);
  }
  function aktualisieren() {
    freigabenLaden();
    if (suche) suchen();
    else laden();
  }

  onMount(() => {
    freigabenLaden();
    hochladenEinrichten({
      frage: (p) =>
        fragen({
          titel: tx('ex.up.existiert.titel', { n: p.name }),
          text: tx('ex.up.existiert.text', { p: '/' + join(p.freigabe, p.pfad) }),
          alleText: tx('ex.up.existiert.alle'),
          knoepfe: [
            { wert: 'ueberspringen', label: tx('ex.konflikt.ueberspringen') },
            { wert: 'ersetzen', label: tx('ex.konflikt.ersetzen'), art: 'primary' },
          ],
          abbruch: 'ueberspringen',
        }).then(([wahl, alle]) => ({ wahl, alle })),
      fertig: (p) => {
        if (p.freigabe === freigabe && (p.pfad === pfad || eltern(p.pfad) === pfad)) nachladenBald();
      },
    });
    return () => clearTimeout(bald);
  });

  function fragen(f) {
    return new Promise((res) => {
      frage = { ...f, antwort: (wert, alle) => res([wert, alle]) };
    });
  }

  // ---------------------------------------------------------- rows
  const coll = $derived(new Intl.Collator(locale(), { numeric: true, sensitivity: 'base' }));
  function zeile(e, p) {
    const a = art(e);
    const pk = !!papierkorb && p === papierkorb;
    return { e, a, pfad: p, papierkorb: pk, sym: symbolFuer(e, a, pk) };
  }
  const zeilen = $derived.by(() => {
    let l;
    if (suche?.treffer) l = suche.treffer.map((t) => zeile(t, join(t.ordner, t.name)));
    else if (daten) {
      let e = daten.eintraege;
      if (!versteckte) e = e.filter((x) => !x.name.startsWith('.'));
      const f = filter.trim().toLowerCase();
      if (f) e = e.filter((x) => x.name.toLowerCase().includes(f));
      l = e.map((x) => zeile(x, join(pfad, x.name)));
    } else return [];
    const { feld, ab } = sortierung;
    const wert = (z) => (feld === 'groesse' ? z.e.groesse || 0 : feld === 'zeit' ? z.e.zeit : feld === 'typ' ? z.a + z.e.name.split('.').pop() : z.e.name);
    return l.sort((a, b) => {
      const oa = a.a === 'ordner' ? 0 : 1;
      const ob = b.a === 'ordner' ? 0 : 1;
      if (oa !== ob) return oa - ob;
      const x = wert(a);
      const y = wert(b);
      const r = typeof x === 'string' ? coll.compare(x, y) : x - y;
      return (ab ? -r : r) || coll.compare(a.e.name, b.e.name);
    });
  });
  const gewaehlt = $derived(zeilen.filter((z) => auswahl.has(z.pfad)));
  const nutzbar = (z) => !z.e.broken && z.a !== 'aussen';
  const groesseAuswahl = $derived(gewaehlt.reduce((s, z) => s + (z.a === 'ordner' ? 0 : z.e.groesse || 0), 0));

  function sortiere(feld) {
    sortierung = { feld, ab: sortierung.feld === feld ? !sortierung.ab : feld === 'zeit' || feld === 'groesse' };
  }
  function setzeModus(m) {
    modus = m;
    merken('modus', m);
  }
  function versteckteUmschalten() {
    versteckte = !versteckte;
    merken('versteckte', versteckte ? '1' : '');
  }

  // ---------------------------------------------------------- open, preview, download
  function oeffnen(z) {
    if (!z || z.e.broken) return;
    if (z.a === 'aussen') return toast(tx('ex.link.aussen'), 'error', 6000);
    if (z.a === 'ordner') {
      if (!z.e.readable) return toast(tx('ex.f.denied'), 'error');
      nachLaden = { fokus: null };
      return oeffneOrdner(freigabe, z.pfad);
    }
    if (z.a === 'sonst') return;
    if (vorschaubar(z.a)) {
      const l = zeilen.filter((x) => vorschaubar(x.a) && !x.e.broken);
      vorschau = { open: true, liste: l, index: Math.max(0, l.indexOf(z)) };
      return;
    }
    herunterladen(dateiUrl(freigabe, z.pfad));
  }
  function herunterladenAuswahl(liste = gewaehlt) {
    const sel = liste.filter(nutzbar);
    if (!sel.length) return;
    if (sel.length === 1 && sel[0].a !== 'ordner') herunterladen(dateiUrl(freigabe, sel[0].pfad));
    else herunterladen(zipUrl(freigabe, sel.map((z) => z.pfad)));
  }

  // ---------------------------------------------------------- changes
  const ROUTE = { ordner: 'folder', umbenennen: 'rename', verschieben: 'move', loeschen: 'delete' };
  async function aendern(pfadApi, body) {
    pfadApi = ROUTE[pfadApi] || pfadApi;
    return exIn(await api('/api/explorer/' + pfadApi, { method: 'POST', body: exOut({ freigabe, ...body }) }));
  }
  function freierName(basisName) {
    const da = new Set((daten?.eintraege || []).map((e) => e.name.toLowerCase()));
    if (!da.has(basisName.toLowerCase())) return basisName;
    for (let i = 2; i < 1000; i++) if (!da.has(`${basisName} (${i})`.toLowerCase())) return `${basisName} (${i})`;
    return basisName + ' ' + Date.now();
  }
  async function neuerOrdner() {
    if (!freigabe || suche || !schreibbar) return;
    const name = freierName(tx('ex.neuerOrdnerName'));
    try {
      const r = await aendern('ordner', { pfad, name });
      nachLaden = { fokus: r.pfad, umbenennen: true };
      laden();
    } catch (e) {
      toast(fehlerText(e), 'error', 8000);
    }
  }
  function umbenennenStart(z) {
    if (!z || !nutzbar(z) || z.papierkorb) return;
    auswahl.clear();
    auswahl.add(z.pfad);
    fokus = z.pfad;
    umbenennen = z.pfad;
  }
  async function umbenennenFertig(z, neu) {
    umbenennen = '';
    if (!neu || neu === z.e.name) return;
    try {
      const r = await aendern('umbenennen', { pfad: z.pfad, name: neu });
      if (suche) return suchen();
      nachLaden = { fokus: r.pfad };
      laden();
    } catch (e) {
      toast(fehlerText(e), 'error', 8000);
    }
  }

  function ergebnisMelden(r, okKey, zahl) {
    const fehlerListe = r.fehler || [];
    if (fehlerListe.length) {
      toast(tx('ex.teilFehler', { n: fehlerListe.length, m: zahl, e: fehlerListe[0].fehler }), 'error', 10000);
    }
    if (r.erledigt) toast(tx(okKey, { n: r.erledigt }));
  }

  async function loeschen(endgueltig = false, liste = gewaehlt) {
    const sel = liste.filter(nutzbar);
    if (!sel.length || !freigabe) return;
    if (sel.length === 1 && sel[0].papierkorb) return papierkorbLeeren();
    const imPk = imPapierkorb || sel.every((z) => papierkorb && z.pfad.startsWith(papierkorb + '/'));
    const perm = endgueltig || !fInfo?.papierkorb || imPk;
    const namen = sel.map((z) => z.e.name);
    const ok = perm
      ? await confirm({
          title: tx('ex.endgueltig.titel', { n: sel.length }),
          detail: (!fInfo?.papierkorb ? tx('ex.endgueltig.keinPk') : '') + tx('ex.endgueltig.text'),
          items: namen.slice(0, 10).concat(namen.length > 10 ? ['…'] : []),
          confirmLabel: tx('ex.endgueltig.ok'),
          danger: true,
        })
      : await confirm({
          title: tx('ex.loeschen.titel', { n: sel.length }),
          detail: tx('ex.loeschen.text', { p: papierkorb || '#recycle' }),
          items: namen.slice(0, 10).concat(namen.length > 10 ? ['…'] : []),
          confirmLabel: tx('ex.loeschen.ok'),
        });
    if (!ok) return;
    try {
      const r = await aendern('loeschen', { pfade: sel.map((z) => z.pfad), endgueltig: perm });
      ergebnisMelden(r, perm ? 'ex.geloescht' : 'ex.imPapierkorb', sel.length);
      auswahl.clear();
    } catch (e) {
      toast(fehlerText(e), 'error', 8000);
    }
    nachladenBald();
  }
  async function papierkorbLeeren() {
    if (!papierkorb) return;
    const ok = await confirm({
      title: tx('ex.papierkorb.leeren.titel', { f: freigabe }),
      detail: tx('ex.endgueltig.text'),
      confirmLabel: tx('ex.papierkorb.leeren'),
      danger: true,
    });
    if (!ok) return;
    try {
      await aendern('loeschen', { pfade: [papierkorb], endgueltig: true });
      toast(tx('ex.papierkorb.geleert'));
    } catch (e) {
      toast(fehlerText(e), 'error', 8000);
    }
    nachladenBald();
  }

  // move or copy; conflicts are asked for once
  async function uebertragen({ quelle, pfade, zielFreigabe, zielPfad, kopieren }) {
    const body = { freigabe: quelle, pfade, ziel_freigabe: zielFreigabe, ziel: zielPfad, kopieren, konflikt: '' };
    const okKey = kopieren ? 'ex.kopiert' : 'ex.verschoben';
    let r;
    try {
      r = exIn(await api('/api/explorer/move', { method: 'POST', body: exOut(body) }));
    } catch (e) {
      toast(fehlerText(e), 'error', 8000);
      return;
    }
    let erledigt = r.erledigt;
    const konflikte = r.fehler.filter((x) => x.art === 'conflict');
    const andere = r.fehler.filter((x) => x.art !== 'conflict');
    if (konflikte.length) {
      const [wahl] = await fragen({
        titel: tx('ex.konflikt.titel', { n: konflikte.length }),
        text: kopieren ? tx('ex.konflikt.text') : '',
        namen: konflikte.map((k) => basis(k.pfad)),
        knoepfe: [
          { wert: 'ueberspringen', label: tx('ex.konflikt.ueberspringen') },
          { wert: 'beide', label: tx('ex.konflikt.beide') },
          { wert: 'ersetzen', label: tx('ex.konflikt.ersetzen'), art: 'primary' },
        ],
        abbruch: 'ueberspringen',
      });
      if (wahl !== 'ueberspringen') {
        try {
          const r2 = exIn(await api('/api/explorer/move', { method: 'POST', body: exOut({ ...body, pfade: konflikte.map((k) => k.pfad), konflikt: wahl }) }));
          erledigt += r2.erledigt;
          andere.push(...r2.fehler);
        } catch (e) {
          andere.push({ fehler: fehlerText(e) });
        }
      }
    }
    ergebnisMelden({ erledigt, fehler: andere }, okKey, pfade.length);
    nachladenBald();
  }

  function zuAblage(ausschneiden) {
    const sel = gewaehlt.filter(nutzbar);
    if (!sel.length) return;
    ablage = { freigabe, pfade: sel.map((z) => z.pfad), ausschneiden };
  }
  function einfuegen(zielPfad = pfad) {
    if (!ablage || !freigabe || suche) return;
    const a = ablage;
    if (a.ausschneiden) ablage = null;
    uebertragen({ quelle: a.freigabe, pfade: a.pfade, zielFreigabe: freigabe, zielPfad, kopieren: !a.ausschneiden });
  }
  function zielWaehlen(kopieren) {
    const sel = gewaehlt.filter(nutzbar);
    if (!sel.length) return;
    ziel = { open: true, kopieren, pfade: sel.map((z) => z.pfad), quelle: freigabe };
  }

  // ---------------------------------------------------------- upload
  let gruppe = 0;
  function dateienGewaehlt(ev) {
    const files = [...(ev.currentTarget.files || [])];
    ev.currentTarget.value = '';
    if (!files.length) return;
    einreihen(files.map((f) => ({ art: 'datei', file: f, freigabe, pfad, name: f.name })), ++gruppe);
  }
  async function ablegenDateien(dt, zielPfad = pfad) {
    if (!freigabe || suche) return;
    const f = freigabe;
    const l = await ausAblage(dt);
    if (l.length) einreihen(l.map((x) => ({ art: x.art, file: x.file, freigabe: f, pfad: join(zielPfad, x.rel), name: x.name })), ++gruppe);
  }
  function ablegenIntern(d, zielPfad, kopieren, zielFreigabe = freigabe) {
    if (!d?.pfade?.length || suche) return;
    if (d.pfade.includes(zielPfad) && d.freigabe === zielFreigabe) return;
    uebertragen({ quelle: d.freigabe, pfade: d.pfade, zielFreigabe, zielPfad, kopieren: kopieren || d.freigabe !== zielFreigabe });
  }
  // drop targets outside the list (breadcrumbs, shares)
  const MIME = 'application/x-ananas-explorer';
  function zielUeber(ev) {
    const t = ev.dataTransfer?.types || [];
    if (!t.includes(MIME) && !t.includes('Files')) return;
    ev.preventDefault();
    ev.stopPropagation();
  }
  function zielAblegen(ev, f, p) {
    const t = ev.dataTransfer?.types || [];
    ev.preventDefault();
    ev.stopPropagation();
    ueberHaupt = false;
    if (t.includes(MIME)) {
      try {
        ablegenIntern(JSON.parse(ev.dataTransfer.getData(MIME)), p, ev.ctrlKey, f);
      } catch {}
    } else if (t.includes('Files') && f === freigabe) ablegenDateien(ev.dataTransfer, p);
  }
  let ueberTimer = 0;
  function hauptUeber(ev) {
    if (!freigabe || suche || !(ev.dataTransfer?.types || []).includes('Files')) return;
    ev.preventDefault();
    ev.dataTransfer.dropEffect = schreibbar ? 'copy' : 'none';
    ueberHaupt = true;
    clearTimeout(ueberTimer);
    ueberTimer = setTimeout(() => (ueberHaupt = false), 200);
  }
  function hauptAblegen(ev) {
    if (!(ev.dataTransfer?.types || []).includes('Files')) return;
    ev.preventDefault();
    ueberHaupt = false;
    if (schreibbar) ablegenDateien(ev.dataTransfer, pfad);
  }

  // ---------------------------------------------------------- search
  let sucheNr = 0;
  async function suchen() {
    const text = (suche?.text || filter).trim();
    if (!text || !freigabe) return;
    const nr = ++sucheNr;
    suche = { text, treffer: suche?.text === text ? suche.treffer : null, abgebrochen: '', laeuft: true };
    auswahl.clear();
    try {
      const r = exIn(await api(sucheUrl(freigabe, pfad, text)));
      if (nr !== sucheNr || !suche) return;
      suche = { text, treffer: r.treffer, abgebrochen: r.abgebrochen, laeuft: false };
    } catch (e) {
      if (nr !== sucheNr) return;
      suche = null;
      toast(fehlerText(e), 'error', 8000);
    }
  }
  function sucheSchliessen() {
    suche = null;
    sucheNr++;
    auswahl.clear();
    laden();
  }

  // ---------------------------------------------------------- context menu
  function menueOeffnen(z, x, y) {
    if (!freigabe) return;
    const sel = gewaehlt.filter(nutzbar);
    const eins = sel.length === 1 ? sel[0] : null;
    const s = schreibbar;
    let punkte;
    if (!z) {
      punkte = [
        { label: tx('ex.neuerOrdner'), icon: sym.neuerOrdner, aktion: neuerOrdner, aus: !s || !!suche },
        { label: tx('ex.hochladen'), icon: sym.hochladen, aktion: () => dateiwahl.click(), aus: !s || !!suche },
        { label: tx('ex.einfuegen'), icon: sym.einfuegen, aktion: () => einfuegen(), aus: !ablage || !s || !!suche, kurz: tx('ex.k.strg') + '+V' },
        { trenner: true },
        { label: tx('ex.alleWaehlen'), aktion: () => zeilen.forEach((z) => auswahl.add(z.pfad)), kurz: tx('ex.k.strg') + '+A' },
        { label: tx('ex.alsZip'), icon: sym.herunterladen, aktion: () => herunterladen(zipUrl(freigabe, [pfad || '.'])), aus: !pfad },
        { label: tx('ex.aktualisieren'), icon: sym.neu, aktion: aktualisieren },
      ];
      if (imPapierkorb && pfad === papierkorb) punkte.push({ trenner: true }, { label: tx('ex.papierkorb.leeren'), icon: sym.loeschen, aktion: papierkorbLeeren, gefahr: true });
    } else {
      const nurOrdner = eins?.a === 'ordner';
      punkte = [
        { label: nurOrdner || !eins ? tx('ex.oeffnen') : vorschaubar(eins.a) ? tx('ex.vorschau') : tx('ex.oeffnen'), icon: nurOrdner ? sym.ordner : sym.auge, aktion: () => oeffnen(eins), aus: !eins },
        { label: sel.length === 1 && !nurOrdner ? tx('ex.herunterladen') : tx('ex.alsZip'), icon: sym.herunterladen, aktion: () => herunterladenAuswahl(), aus: !sel.length },
        { trenner: true },
        { label: tx('ex.ausschneiden'), icon: sym.ausschneiden, aktion: () => zuAblage(true), aus: !sel.length || !s, kurz: tx('ex.k.strg') + '+X' },
        { label: tx('ex.kopieren'), icon: sym.kopieren, aktion: () => zuAblage(false), aus: !sel.length, kurz: tx('ex.k.strg') + '+C' },
        ...(nurOrdner && ablage ? [{ label: tx('ex.einfuegen'), icon: sym.einfuegen, aktion: () => einfuegen(eins.pfad), aus: !eins.e.schreibbar }] : []),
        { label: tx('ex.verschiebenNach'), icon: sym.verschieben, aktion: () => zielWaehlen(false), aus: !sel.length || !s },
        { label: tx('ex.kopierenNach'), icon: sym.kopieren, aktion: () => zielWaehlen(true), aus: !sel.length },
        { trenner: true },
        { label: tx('ex.umbenennen'), icon: sym.umbenennen, aktion: () => umbenennenStart(eins), aus: !eins || !s || eins.papierkorb, kurz: 'F2' },
      ];
      if (eins?.papierkorb) punkte.push({ label: tx('ex.papierkorb.leeren'), icon: sym.loeschen, aktion: papierkorbLeeren, gefahr: true });
      else {
        if (fInfo?.papierkorb && !imPapierkorb) punkte.push({ label: tx('ex.loeschen'), icon: sym.loeschen, aktion: () => loeschen(false), aus: !sel.length || !s, kurz: tx('ex.k.entf') });
        punkte.push({ label: tx('ex.endgueltig'), icon: sym.loeschen, aktion: () => loeschen(true), aus: !sel.length || !s, gefahr: true, kurz: fInfo?.papierkorb ? tx('ex.k.umschalt') + '+' + tx('ex.k.entf') : tx('ex.k.entf') });
      }
    }
    menue = { x, y, punkte, label: z ? tx('ex.menue', { n: z.e.name }) : tx('ex.menueOrdner') };
  }
  function menueZu(zurueckZurListe) {
    menue = null;
    // back to the list, unless the chosen action took the focus (rename field, dialog)
    if (zurueckZurListe)
      tick().then(() => {
        const a = document.activeElement;
        if (!a || a === document.body) wurzel?.querySelector('.eintraege')?.focus({ preventScroll: true });
      });
  }

  const aktionen = {
    oeffnen,
    menue: menueOeffnen,
    loeschen: (perm) => loeschen(perm),
    umbenennen: umbenennenStart,
    umbenennenFertig,
    kopieren: () => zuAblage(false),
    ausschneiden: () => schreibbar && zuAblage(true),
    einfuegen: () => schreibbar && einfuegen(),
    hoch: hochGehen,
    zurueck,
    vor,
    sortiere,
    ablegenDateien,
    ablegenIntern,
    ausgeschnitten: (p) => !!ablage?.ausschneiden && ablage.freigabe === freigabe && ablage.pfade.includes(p),
  };

  const krumen = $derived(pfad ? pfad.split('/') : []);
  let krumenEl = $state();
  $effect(() => {
    krumen;
    tick().then(() => krumenEl && (krumenEl.scrollLeft = krumenEl.scrollWidth));
  });
  const leerText = $derived(suche ? (suche.laeuft ? tx('ex.suche.laeuft') : tx('ex.suche.keine')) : filter.trim() ? tx('ex.keinTreffer', { q: filter.trim() }) : tx('ex.leer') + (schreibbar ? ' ' + tx('ex.leer.drop') : ''));
  const zeitreiseZiel = $derived('/snapshots?' + new URLSearchParams({ share: freigabe, path: pfad }));
</script>

<div class="explorer" class:im-fenster={imFenster} bind:this={wurzel}>
  <h1 class="sr-only">{tx('ex.titel')}{freigabe ? ' – ' + anzeige(freigabe) : ''}</h1>
  <div class="ex-leiste oben">
    <div class="nav">
      <button class="btn ghost icon small" type="button" onclick={zurueck} disabled={vpos <= 0} title="{tx('ex.zurueck')} (Alt+←)" aria-label={tx('ex.zurueck')}><sym.zurueck size={17} /></button>
      <button class="btn ghost icon small" type="button" onclick={vor} disabled={vpos >= verlauf.length - 1} title="{tx('ex.vor')} (Alt+→)" aria-label={tx('ex.vor')}><sym.vor size={17} /></button>
      <button class="btn ghost icon small" type="button" onclick={hochGehen} disabled={!freigabe} title="{tx('ex.hoch')} (Alt+↑)" aria-label={tx('ex.hoch')}><sym.hoch size={17} /></button>
    </div>
    <nav class="krumen" aria-label={tx('ex.pfad')} bind:this={krumenEl}>
      <button type="button" class="krume" onclick={() => gehe('')} aria-current={!freigabe ? 'page' : undefined}><sym.freigabe size={15} /><span class="lbl">{tx('ex.freigaben')}</span></button>
      {#if freigabe}
        <span class="trenn" aria-hidden="true">›</span>
        <button type="button" class="krume" onclick={() => oeffneOrdner(freigabe, '')} aria-current={!pfad ? 'page' : undefined} ondragover={zielUeber} ondrop={(e) => zielAblegen(e, freigabe, '')}>{anzeige(freigabe)}</button>
        {#each krumen as k, i (i)}
          {@const p = krumen.slice(0, i + 1).join('/')}
          <span class="trenn" aria-hidden="true">›</span>
          <button type="button" class="krume" onclick={() => oeffneOrdner(freigabe, p)} aria-current={i === krumen.length - 1 ? 'page' : undefined} ondragover={zielUeber} ondrop={(e) => zielAblegen(e, freigabe, p)}>{k}</button>
        {/each}
      {/if}
    </nav>
    {#if freigabe}
      <form class="suche" role="search" onsubmit={(e) => (e.preventDefault(), suchen())}>
        <sym.filter size={15} aria-hidden="true" />
        <input type="search" bind:value={filter} placeholder={tx('ex.filter')} aria-label={tx('ex.filter')} onkeydown={(e) => e.key === 'Escape' && filter && (e.stopPropagation(), (filter = ''))} />
        <button class="btn ghost icon small" type="submit" disabled={!filter.trim()} title={tx('ex.suchen')} aria-label={tx('ex.suchen')}><sym.suche size={16} /></button>
      </form>
    {/if}
  </div>

  {#if freigabe}
    <div class="ex-leiste werkzeuge" role="toolbar" aria-label={tx('ex.menueOrdner')}>
      <button class="btn small" type="button" onclick={neuerOrdner} disabled={!schreibbar || !!suche}><sym.neuerOrdner size={16} /><span class="lbl">{tx('ex.neuerOrdner')}</span></button>
      <button class="btn small primary" type="button" onclick={() => dateiwahl.click()} disabled={!schreibbar || !!suche}><sym.hochladen size={16} /><span class="lbl">{tx('ex.hochladen')}</span></button>
      <span class="strich" aria-hidden="true"></span>
      <button class="btn ghost small" type="button" onclick={() => herunterladenAuswahl()} disabled={!gewaehlt.length} title={tx('ex.herunterladen')}><sym.herunterladen size={16} /><span class="lbl">{tx('ex.herunterladen')}</span></button>
      <button class="btn ghost icon small" type="button" onclick={() => umbenennenStart(gewaehlt[0])} disabled={gewaehlt.length !== 1 || !schreibbar} title="{tx('ex.umbenennen')} (F2)" aria-label={tx('ex.umbenennen')}><sym.umbenennen size={16} /></button>
      <button class="btn ghost icon small" type="button" onclick={() => zielWaehlen(false)} disabled={!gewaehlt.length || !schreibbar} title={tx('ex.verschiebenNach')} aria-label={tx('ex.verschiebenNach')}><sym.verschieben size={16} /></button>
      <button class="btn ghost icon small" type="button" onclick={() => zielWaehlen(true)} disabled={!gewaehlt.length} title={tx('ex.kopierenNach')} aria-label={tx('ex.kopierenNach')}><sym.kopieren size={16} /></button>
      <button class="btn ghost icon small" type="button" onclick={() => einfuegen()} disabled={!ablage || !schreibbar || !!suche} title="{tx('ex.einfuegen')} ({tx('ex.k.strg')}+V)" aria-label={tx('ex.einfuegen')}><sym.einfuegen size={16} /></button>
      <button class="btn ghost icon small danger" type="button" onclick={() => loeschen(false)} disabled={!gewaehlt.length || !schreibbar} title="{tx('ex.loeschen')} ({tx('ex.k.entf')})" aria-label={tx('ex.loeschen')}><sym.loeschen size={16} /></button>
      <span class="spacer"></span>
      {#if fInfo?.zeitreise}
        <a class="btn ghost small" href={zeitreiseZiel} title={tx('ex.zeitreise.text')}><sym.zeitreise size={16} /><span class="lbl">{tx('ex.zeitreise')}</span></a>
      {/if}
      <button class="btn ghost icon small" type="button" onclick={versteckteUmschalten} aria-pressed={versteckte} title={tx('ex.versteckte')} aria-label={tx('ex.versteckte')}>
        {#if versteckte}<sym.auge size={16} />{:else}<sym.augeZu size={16} />{/if}
      </button>
      <div class="umschalter" role="group" aria-label={tx('ex.ansicht')}>
        <button type="button" class:an={modus === 'liste'} aria-pressed={modus === 'liste'} onclick={() => setzeModus('liste')} title={tx('ex.liste')} aria-label={tx('ex.liste')}><sym.liste size={16} /></button>
        <button type="button" class:an={modus === 'kacheln'} aria-pressed={modus === 'kacheln'} onclick={() => setzeModus('kacheln')} title={tx('ex.kacheln')} aria-label={tx('ex.kacheln')}><sym.kacheln size={16} /></button>
      </div>
      <button class="btn ghost icon small" type="button" onclick={aktualisieren} title={tx('ex.aktualisieren')} aria-label={tx('ex.aktualisieren')}><sym.neu size={16} /></button>
    </div>
  {/if}

  {#if inTenant()}
    <div class="ex-leiste speicher"><TenantUsage compact /></div>
  {/if}

  <div class="koerper">
    <nav class="seite" aria-label={tx('ex.freigaben')}>
      <p class="seite-titel">{tx('ex.freigaben')}</p>
      {#each nurFreigaben as fr (fr.name)}
        <button type="button" class="freigabe" class:aktiv={fr.name === freigabe} aria-current={fr.name === freigabe ? 'location' : undefined} onclick={() => oeffneOrdner(fr.name, '')}
          ondragover={zielUeber} ondrop={(e) => zielAblegen(e, fr.name, '')} title={inTenant() ? tt('files.mine.d') : fr.comment || fr.name}>
          <sym.freigabe size={16} /><span class="n">{anzeige(fr.name)}</span>{#if !fr.schreibbar}<sym.schloss size={13} aria-label={tx('ex.nurLesen')} />{/if}
        </button>
      {/each}
      {#if nurOrte.length}
        <p class="seite-titel" title={tx('ex.orte.hinweis')}>{tx('ex.orte')}</p>
        {#each nurOrte as fr (fr.name)}
          <button type="button" class="freigabe" class:aktiv={fr.name === freigabe} aria-current={fr.name === freigabe ? 'location' : undefined} onclick={() => oeffneOrdner(fr.name, '')}
            ondragover={zielUeber} ondrop={(e) => zielAblegen(e, fr.name, '')} title={inTenant() ? tt('files.mine.d') : fr.comment || fr.name}>
            <sym.freigabe size={16} /><span class="n">{anzeige(fr.name)}</span>{#if !fr.schreibbar}<sym.schloss size={13} aria-label={tx('ex.nurLesen')} />{/if}
          </button>
        {/each}
      {/if}
    </nav>

    <section class="haupt" aria-busy={laedt} ondragover={hauptUeber} ondrop={hauptAblegen} aria-label={tx('ex.dateien')}>
      {#if !freigabe}
        {#if freigabenFehler}
          <ErrorState title={tx('ex.nichtVerfuegbar')} detail={fehlerText(freigabenFehler)} onretry={freigabenLaden} />
        {:else if !freigaben}
          <Loading rows={4} />
        {:else if !freigaben.length}
          <p class="leer">{tx('ex.keineFreigaben')}</p>
        {:else}
          <div class="uebersicht">
            <p class="leise">{tx('ex.freigaben.intro')}</p>
            <div class="karten">
              {#each [...nurFreigaben, ...nurOrte] as fr (fr.name)}
                <button type="button" class="karte" onclick={() => oeffneOrdner(fr.name, '')}>
                  <span class="ks"><sym.freigabe size={26} strokeWidth={1.6} /></span>
                  <span class="kt"><b>{anzeige(fr.name)}</b><span class="leise">{inTenant() ? tt('files.mine.d') : fr.comment || ''}</span></span>
                  {#if fr.local_only}<span class="marken"><span class="etikett" title={tx('ex.orte.hinweis')}>{tx('ex.ort')}</span></span>{/if}
                  <span class="marken">
                    {#if !fr.schreibbar}<span class="etikett warn">{tx('ex.nurLesen')}</span>{/if}
                    {#if fr.papierkorb}<span class="etikett" title={tx('ex.papierkorb')}><sym.papierkorb size={12} /></span>{/if}
                    {#if fr.zeitreise}<span class="etikett blau" title={tx('ex.zeitreise.text')}><sym.zeitreise size={12} /></span>{/if}
                  </span>
                </button>
              {/each}
            </div>
          </div>
        {/if}
      {:else if fehler}
        <div class="polster"><ErrorState title={fehlerText(fehler)} onretry={laden} /></div>
      {:else if !daten && !suche}
        <div class="polster"><Loading rows={6} /></div>
      {:else}
        {#if suche}
          <div class="band blau">
            <sym.suche size={16} />
            <span>
              <b>{tx('ex.suche.titel', { q: suche.text })}</b>
              {#if suche.treffer}· {tx('ex.suche.treffer', { n: suche.treffer.length })}{/if}
              {#if ['zeit', 'time'].includes(suche.abgebrochen)}<span class="block">{tx('ex.suche.zeit')}</span>{/if}
              {#if ['treffer', 'hits'].includes(suche.abgebrochen)}<span class="block">{tx('ex.suche.trefferMax', { n: suche.treffer.length })}</span>{/if}
              {#if ['umfang', 'scope'].includes(suche.abgebrochen)}<span class="block">{tx('ex.suche.umfang')}</span>{/if}
            </span>
            <button class="btn small" type="button" onclick={sucheSchliessen}>{tx('ex.suche.schliessen')}</button>
          </div>
        {:else if imPapierkorb}
          <div class="band"><sym.papierkorb size={16} /><span>{tx('ex.papierkorb.hinweis')}</span>
            {#if pfad === papierkorb && daten?.eintraege.length}<button class="btn small danger" type="button" onclick={papierkorbLeeren}>{tx('ex.papierkorb.leeren')}</button>{/if}
          </div>
        {:else if daten && !daten.schreibbar}
          <div class="band warn"><sym.schloss size={15} /><span>{tx('ex.nurLesen')}</span></div>
        {/if}
        {#if daten?.truncated && !suche}
          <div class="band warn"><span>{tx('ex.abgeschnitten', { n: daten.eintraege.length })}</span></div>
        {/if}
        <Eintraege {zeilen} {modus} {freigabe} {sortierung} {auswahl} bind:fokus {umbenennen} mitOrdner={!!suche} leer={leerText} {aktionen} />
      {/if}
      {#if ueberHaupt}
        <div class="ablage-hinweis" class:nein={!schreibbar} aria-hidden="true">
          <sym.hochladen size={28} />{schreibbar ? tx('ex.drop', { p: '/' + join(freigabe, pfad) }) : tx('ex.nurLesen')}
        </div>
      {/if}
    </section>
  </div>

  <footer class="ex-status">
    {#if freigabe && (daten || suche)}
      <span class="num">{tx('ex.elemente', { n: zeilen.length })}</span>
      {#if gewaehlt.length}<span class="num">· {tx('ex.ausgewaehlt', { n: gewaehlt.length })}{groesseAuswahl ? ` (${bytes(groesseAuswahl)})` : ''}</span>{/if}
    {/if}
    <span class="spacer"></span>
    {#if ablage}
      <span class="ablage">
        {#if ablage.ausschneiden}<sym.ausschneiden size={13} />{:else}<sym.kopieren size={13} />{/if}
        {tx(ablage.ausschneiden ? 'ex.ablage.ausschneiden' : 'ex.ablage.kopieren', { n: ablage.pfade.length })}
        <button class="btn ghost icon small" type="button" onclick={() => (ablage = null)} title={tx('ex.ablage.leeren')} aria-label={tx('ex.ablage.leeren')}><sym.zu size={13} /></button>
      </span>
    {/if}
    {#if uploads.liste.length && !uploads.offen}
      <button class="btn ghost small" type="button" onclick={() => (uploads.offen = true)}><sym.hochladen size={14} />{tx('ex.up.titel')}</button>
    {/if}
  </footer>

  <Uebertragungen />
  <input class="sr-only" type="file" multiple bind:this={dateiwahl} onchange={dateienGewaehlt} tabindex="-1" aria-hidden="true" />
</div>

{#if menue}
  <Menue x={menue.x} y={menue.y} punkte={menue.punkte} label={menue.label} onclose={menueZu} />
{/if}
<Betrachter bind:open={vorschau.open} {freigabe} liste={vorschau.liste} bind:index={vorschau.index} />
{#if freigaben}
  <Zielwahl
    bind:open={ziel.open}
    freigaben={freigaben.filter((f) => f.schreibbar)}
    start={{ freigabe: fInfo?.schreibbar ? freigabe : freigaben.find((f) => f.schreibbar)?.name || freigabe, pfad: fInfo?.schreibbar ? pfad : '' }}
    titel={tx(ziel.kopieren ? 'ex.ziel.kopieren' : 'ex.ziel.verschieben', { n: ziel.pfade.length })}
    knopf={tx(ziel.kopieren ? 'ex.ziel.hierKopieren' : 'ex.ziel.hierVerschieben')}
    onwahl={(z) => uebertragen({ quelle: ziel.quelle, pfade: ziel.pfade, zielFreigabe: z.freigabe, zielPfad: z.pfad, kopieren: ziel.kopieren })}
  />
{/if}
<Frage bind:frage />

<style>
  .explorer {
    position: relative;
    display: flex;
    flex-direction: column;
    height: max(460px, calc(100dvh - 170px));
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche);
    overflow: hidden;
    container-type: inline-size;
  }
  .explorer.im-fenster {
    height: 100%;
    min-height: 300px;
  }
  .ex-leiste {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 8px;
    border-bottom: 1px solid var(--linie);
  }
  .oben {
    background: var(--flaeche-2);
  }
  .nav {
    display: flex;
    gap: 2px;
    flex: none;
  }
  .krumen {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 2px;
    height: 34px;
    padding: 0 6px;
    border: 1px solid var(--linie-feld);
    border-radius: var(--r-bedien);
    background: var(--flaeche);
    overflow-x: auto;
    scrollbar-width: none;
    white-space: nowrap;
  }
  .krume {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: none;
    max-width: 240px;
    padding: 3px 7px;
    border: 0;
    border-radius: 6px;
    background: none;
    color: var(--text-2);
    font: inherit;
    font-size: var(--t-sm);
    cursor: pointer;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .krume:hover {
    background: var(--flaeche-3);
    color: var(--text);
  }
  .krume[aria-current] {
    color: var(--text);
    font-weight: 600;
  }
  .trenn {
    color: var(--text-3);
    flex: none;
  }
  .suche {
    display: flex;
    align-items: center;
    gap: 6px;
    flex: 0 1 260px;
    min-width: 140px;
    height: 34px;
    padding: 0 2px 0 10px;
    border: 1px solid var(--linie-feld);
    border-radius: var(--r-bedien);
    background: var(--flaeche);
    color: var(--text-3);
  }
  .suche:focus-within {
    border-color: var(--taste);
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--taste) 24%, transparent);
  }
  .suche input {
    flex: 1;
    min-width: 0;
    border: 0;
    background: none;
    color: var(--text);
    font: inherit;
    font-size: var(--t-sm);
    outline: none;
  }
  .werkzeuge {
    flex-wrap: wrap;
  }
  .strich {
    width: 1px;
    height: 22px;
    margin: 0 4px;
    background: var(--linie);
  }
  .umschalter {
    display: inline-flex;
    padding: 2px;
    border: 1px solid var(--linie-2);
    border-radius: var(--r-bedien);
    background: var(--flaeche-2);
  }
  .umschalter button {
    display: grid;
    place-items: center;
    width: 30px;
    height: 26px;
    border: 0;
    border-radius: 6px;
    background: none;
    color: var(--text-2);
    cursor: pointer;
  }
  .umschalter button.an {
    background: var(--flaeche);
    color: var(--text);
    box-shadow: var(--tiefe-1);
  }
  .koerper {
    flex: 1;
    min-height: 0;
    display: flex;
  }
  .seite {
    flex: none;
    width: 196px;
    padding: 10px 8px;
    border-right: 1px solid var(--linie);
    background: var(--flaeche-2);
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .seite-titel {
    margin: 0 0 4px;
    padding: 0 10px;
    font-size: var(--t-xs);
    font-weight: 600;
    color: var(--text-3);
  }
  .freigabe {
    display: flex;
    align-items: center;
    gap: 9px;
    min-height: 34px;
    padding: 0 10px;
    border: 0;
    border-radius: 8px;
    background: none;
    color: var(--text-2);
    font: inherit;
    font-size: var(--t-sm);
    text-align: left;
    cursor: pointer;
  }
  .freigabe .n {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .freigabe:hover {
    background: var(--flaeche-3);
    color: var(--text);
  }
  .freigabe.aktiv {
    background: var(--taste-weich);
    color: var(--text);
    box-shadow: inset 3px 0 0 var(--taste);
  }
  .haupt {
    position: relative;
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .polster {
    padding: var(--a-5);
  }
  .band {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 14px;
    border-bottom: 1px solid var(--linie);
    background: var(--flaeche-2);
    color: var(--text-2);
    font-size: var(--t-sm);
  }
  .band > span {
    flex: 1;
  }
  .band.warn {
    background: var(--warn-weich);
    color: var(--warn-text);
  }
  .band.blau {
    background: var(--taste-weich);
    color: var(--text);
  }
  .block {
    display: block;
    color: var(--text-2);
  }
  .uebersicht {
    padding: var(--a-5);
    overflow: auto;
    display: grid;
    gap: var(--a-4);
    align-content: start;
  }
  .uebersicht p {
    margin: 0;
  }
  .karten {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(230px, 1fr));
    gap: var(--a-3);
  }
  .karte {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 4px 12px;
    align-items: center;
    padding: 14px;
    border: 1px solid var(--linie);
    border-radius: var(--r-gruppe);
    background: var(--flaeche);
    color: var(--text);
    font: inherit;
    text-align: left;
    cursor: pointer;
    box-shadow: var(--kante-oben);
  }
  .karte:hover {
    background: var(--flaeche-2);
    border-color: var(--linie-2);
  }
  .ks {
    grid-row: span 2;
    color: var(--taste);
  }
  .kt {
    display: grid;
    min-width: 0;
  }
  .kt span {
    font-size: var(--t-xs);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .marken {
    display: flex;
    gap: 4px;
    min-height: 0;
  }
  .marken:empty {
    display: none;
  }
  .leer {
    padding: var(--a-6);
    color: var(--text-2);
  }
  .ablage-hinweis {
    position: absolute;
    inset: 8px;
    z-index: 4;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 10px;
    border: 2px dashed var(--taste);
    border-radius: var(--r-gruppe);
    background: color-mix(in srgb, var(--taste-weich) 85%, transparent);
    color: var(--text);
    font-weight: 600;
    pointer-events: none;
  }
  .ablage-hinweis.nein {
    border-color: var(--fehler-text);
    background: color-mix(in srgb, var(--fehler-weich) 85%, transparent);
  }
  .ex-status {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 34px;
    padding: 0 12px;
    border-top: 1px solid var(--linie);
    background: var(--flaeche-2);
    color: var(--text-2);
    font-size: var(--t-xs);
  }
  .ablage {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  /* narrow windows: no side bar, icons only */
  @container (max-width: 900px) {
    .werkzeuge .lbl {
      display: none;
    }
    .werkzeuge .btn.small:not(.icon) {
      padding: 0 9px;
    }
  }
  @container (max-width: 700px) {
    .seite {
      display: none;
    }
    .krume .lbl {
      display: none;
    }
    .suche {
      flex-basis: 150px;
    }
  }
  @container (max-width: 520px) {
    .ex-leiste.oben {
      flex-wrap: wrap;
    }
    .krumen {
      order: 3;
      flex-basis: 100%;
    }
    .suche {
      flex: 1;
    }
  }
</style>
