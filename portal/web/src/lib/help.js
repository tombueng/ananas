// Help texts come from the MkDocs sources in docs/benutzerhandbuch/ — the
// same files make up the printed/online user manual. German is <name>.md,
// English is <name>.en.md (mkdocs-static-i18n "suffix" layout).
// Both languages are separate chunks, loaded on first use of the help.
const texte = { de: null, en: null };
async function sammlung(lang) {
  if (!texte[lang]) texte[lang] = (lang === 'en' ? await import('./help-texte-en.js') : await import('./help-texte-de.js')).default;
  return texte[lang];
}

export const chapters = [
  'index',
  'neu',
  'anmeldung',
  'desktop',
  'uebersicht',
  'dateien',
  'freigaben',
  'snapshots',
  'speicher',
  'apps',
  'katalog',
  'gateway',
  'container',
  'vms',
  'sicherung',
  'pc-sicherung',
  'benutzer',
  'mandanten',
  'anmeldedienst',
  'konto',
  'passkeys',
  'netzwerk',
  'firewall',
  'system',
  'aufgaben',
  'meldungen',
  'pulse-kanaele',
  'pwa',
  'hardware',
  'usv',
  'energie',
  'verlauf',
  'update-verlauf',
  'aufbewahrung',
  'prozesse',
  'protokolle',
  'assistenten',
  'ersteinrichtung',
  'erscheinungsbild',
  'tastatur',
];

export async function loadHelp(name, lang) {
  const base = '../../../docs/benutzerhandbuch/' + name;
  if (lang === 'en') {
    const en = await sammlung('en');
    if (en[base + '.en.md']) return render(en[base + '.en.md']);
  }
  const de = await sammlung('de');
  return de[base + '.md'] ? render(de[base + '.md']) : null;
}

// ---------------- minimal Markdown renderer ----------------
// Supports what the manual uses: headings, paragraphs, lists (two levels),
// tables, fenced code, block quotes, MkDocs admonitions (!!! note "Title"),
// inline code, bold, italic and links. Everything is HTML-escaped first.

const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

export function slug(s) {
  return s
    .toLowerCase()
    .replace(/[äöüß]/g, (c) => ({ ä: 'ae', ö: 'oe', ü: 'ue', ß: 'ss' })[c])
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '');
}

function link(text, href) {
  let target = '';
  if (/^https?:\/\//.test(href)) {
    target = ' target="_blank" rel="noopener noreferrer"';
  } else if (/^mailto:/.test(href)) {
    // keep
  } else {
    // links between manual pages: "hardware.md#lüfter" -> /help/hardware#lüfter
    const m = href.match(/^(?:\.\/)?([a-z0-9-]+)\.md(#.*)?$/);
    if (m) href = '/help/' + m[1] + (m[2] || '');
    else if (href.startsWith('#')) {
      // in-page anchor
    } else if (/^(\.\.\/)/.test(href)) {
      return text; // admin manual etc. is not part of the UI help
    } else if (!href.startsWith('/')) return text;
  }
  return `<a href="${href}"${target}>${text}</a>`;
}

function inline(s) {
  const codes = [];
  s = s.replace(/`([^`]+)`/g, (_, c) => {
    codes.push(c);
    return `\u0000${codes.length - 1}\u0000`;
  });
  s = esc(s);
  s = s.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (_, txt, href) => link(txt, href));
  s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  s = s.replace(/(^|[^*\w])\*([^*\s][^*]*)\*/g, '$1<em>$2</em>');
  s = s.replace(/\+\+([a-z0-9+]+)\+\+/gi, (_, k) => k.split('+').map((x) => `<kbd>${x}</kbd>`).join('+'));
  s = s.replace(/\u0000(\d+)\u0000/g, (_, i) => `<code>${esc(codes[+i])}</code>`);
  return s;
}

export function render(src) {
  src = src.replace(/\r\n/g, '\n').replace(/^---\n[\s\S]*?\n---\n/, '');
  const lines = src.split('\n');
  const out = [];
  let title = '';
  let i = 0;
  let para = [];
  const flush = () => {
    if (para.length) out.push(`<p>${inline(para.join(' '))}</p>`);
    para = [];
  };

  while (i < lines.length) {
    const line = lines[i];
    if (/^\s*$/.test(line)) {
      flush();
      i++;
      continue;
    }
    let m;
    if ((m = line.match(/^```(\w*)/))) {
      flush();
      const buf = [];
      i++;
      while (i < lines.length && !lines[i].startsWith('```')) buf.push(lines[i++]);
      i++;
      out.push(`<pre><code>${esc(buf.join('\n'))}</code></pre>`);
      continue;
    }
    if ((m = line.match(/^(#{1,4})\s+(.*)$/))) {
      flush();
      const level = m[1].length;
      const text = m[2].replace(/\s*\{#[^}]+\}\s*$/, '');
      if (level === 1 && !title) {
        title = text;
      } else {
        out.push(`<h${level} id="${slug(text)}">${inline(text)}</h${level}>`);
      }
      i++;
      continue;
    }
    if ((m = line.match(/^!!!\s+(\w+)(?:\s+"([^"]*)")?/))) {
      flush();
      const kind = m[1];
      const head = m[2];
      const buf = [];
      i++;
      while (i < lines.length && (/^ {4}/.test(lines[i]) || /^\s*$/.test(lines[i]))) {
        buf.push(lines[i].replace(/^ {4}/, ''));
        i++;
      }
      const inner = render(buf.join('\n')).html;
      out.push(`<aside class="adm ${esc(kind)}">${head ? `<p class="adm-title">${inline(head)}</p>` : ''}${inner}</aside>`);
      continue;
    }
    if (/^>\s?/.test(line)) {
      flush();
      const buf = [];
      while (i < lines.length && /^>\s?/.test(lines[i])) buf.push(lines[i++].replace(/^>\s?/, ''));
      out.push(`<blockquote>${render(buf.join('\n')).html}</blockquote>`);
      continue;
    }
    if (/^\|/.test(line) && i + 1 < lines.length && /^\|[\s:|-]+\|?\s*$/.test(lines[i + 1])) {
      flush();
      const cells = (l) => l.replace(/^\||\|\s*$/g, '').split('|').map((c) => c.trim());
      const head = cells(line);
      i += 2;
      const rows = [];
      while (i < lines.length && /^\|/.test(lines[i])) rows.push(cells(lines[i++]));
      out.push(
        `<div class="table-wrap"><table><thead><tr>${head.map((h) => `<th>${inline(h)}</th>`).join('')}</tr></thead><tbody>` +
          rows.map((r) => `<tr>${r.map((c) => `<td>${inline(c)}</td>`).join('')}</tr>`).join('') +
          '</tbody></table></div>',
      );
      continue;
    }
    if (/^(\s*)([-*]|\d+\.)\s+/.test(line)) {
      flush();
      const { html, next } = list(lines, i, 0);
      out.push(html);
      i = next;
      continue;
    }
    para.push(line.trim());
    i++;
  }
  flush();
  return { title, html: out.join('\n') };
}

function list(lines, i, indent) {
  const ordered = /^\s*\d+\./.test(lines[i]);
  const items = [];
  while (i < lines.length) {
    const m = lines[i].match(/^(\s*)([-*]|\d+\.)\s+(.*)$/);
    if (!m) {
      // continuation line of the previous item
      if (items.length && /^\s{2,}\S/.test(lines[i]) && !/^\s*$/.test(lines[i])) {
        items[items.length - 1].text += ' ' + lines[i].trim();
        i++;
        continue;
      }
      break;
    }
    const ind = m[1].length;
    if (ind < indent) break;
    if (ind > indent) {
      const sub = list(lines, i, ind);
      if (items.length) items[items.length - 1].sub += sub.html;
      i = sub.next;
      continue;
    }
    items.push({ text: m[3], sub: '' });
    i++;
  }
  const tag = ordered ? 'ol' : 'ul';
  return { html: `<${tag}>${items.map((it) => `<li>${inline(it.text)}${it.sub}</li>`).join('')}</${tag}>`, next: i };
}
