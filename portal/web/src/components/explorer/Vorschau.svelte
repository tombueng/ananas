<script module>
  // Thumbnails load only while the tile is on screen, at most PARALLEL at a
  // time. A busy server (503) is retried with growing pauses; a picture
  // that cannot be shown (415, 403, …) stays a plain symbol.
  const PARALLEL = 4;
  const PAUSEN = [1000, 2000, 4000, 8000, 15000];
  let laufend = 0;
  const wartend = [];

  function weiter() {
    while (laufend < PARALLEL && wartend.length) wartend.shift()();
  }
  function anmelden(start) {
    wartend.push(start);
    weiter();
  }
  function abmelden(start) {
    const i = wartend.indexOf(start);
    if (i >= 0) wartend.splice(i, 1);
  }
</script>

<script>
  // Tile of a picture: the symbol box stays the same size in every state;
  // the thumbnail covers it once it has arrived.
  let { url, Sym, art = 'bild', papierkorb = false, groesse = 40 } = $props();

  let box = $state();
  let bild = $state(''); // data URL of the thumbnail
  let zustand = $state('wartet'); // wartet | laedt | ok | symbol
  let sichtbar = false;
  let versuch = 0;
  let abbruch = null;
  let timer = 0;
  let belegt = false;

  function frei() {
    if (belegt) {
      belegt = false;
      laufend--;
      weiter();
    }
  }

  async function laden() {
    belegt = true;
    laufend++;
    zustand = 'laedt';
    const ac = (abbruch = new AbortController());
    let wiederholen = false;
    try {
      const r = await fetch(url, { signal: ac.signal, credentials: 'same-origin' });
      if (r.status === 200) {
        const b = await r.blob();
        if (ac.signal.aborted) return;
        // data: URL – the page policy allows img-src 'self' data:, not blob:
        const d = await new Promise((ok, nein) => {
          const fr = new FileReader();
          fr.onload = () => ok(fr.result);
          fr.onerror = () => nein(fr.error);
          fr.readAsDataURL(b);
        });
        if (ac.signal.aborted) return;
        bild = d;
        zustand = 'ok';
        return;
      }
      wiederholen = r.status === 503 || r.status === 502 || r.status === 429;
      if (!wiederholen) zustand = 'symbol';
    } catch (e) {
      if (ac.signal.aborted) return; // scrolled away: aborted() has set the state
      wiederholen = true;
    } finally {
      if (abbruch === ac) abbruch = null;
      frei();
    }
    if (wiederholen) {
      if (versuch >= PAUSEN.length) {
        zustand = 'symbol';
        return;
      }
      zustand = 'wartet';
      timer = setTimeout(() => {
        timer = 0;
        if (sichtbar) anmelden(laden);
      }, PAUSEN[versuch++]);
    }
  }

  function abgebrochen() {
    clearTimeout(timer);
    timer = 0;
    abmelden(laden);
    if (abbruch) {
      abbruch.abort();
      abbruch = null;
      frei();
      zustand = 'wartet';
    }
  }

  $effect(() => {
    if (!box) return;
    const io = new IntersectionObserver(
      (l) => {
        const s = l[l.length - 1].isIntersecting;
        if (s === sichtbar) return;
        sichtbar = s;
        if (zustand === 'ok' || zustand === 'symbol') return;
        if (s) {
          if (!timer && zustand === 'wartet') anmelden(laden);
        } else abgebrochen();
      },
      { rootMargin: '150px' },
    );
    io.observe(box);
    return () => {
      io.disconnect();
      sichtbar = false;
      abgebrochen();
    };
  });

  $effect(() => () => bild && URL.revokeObjectURL(bild));
</script>

<span class="vorschau" bind:this={box} class:ok={zustand === 'ok'}>
  <span class="sym a-{art}" class:pk={papierkorb}><Sym size={groesse} strokeWidth={1.7} aria-hidden="true" /></span>
  {#if bild}<img src={bild} alt="" decoding="async" draggable="false" />{/if}
</span>

<style>
  .vorschau {
    position: relative;
    flex: none;
    display: grid;
    place-items: center;
    width: 100%;
    height: 64px;
    overflow: hidden;
    border-radius: 6px;
  }
  .vorschau.ok {
    background: var(--flaeche-2);
  }
  .sym {
    display: grid;
    place-items: center;
    color: var(--ok-text);
  }
  .vorschau img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: contain;
    background: var(--flaeche-2);
  }
</style>
