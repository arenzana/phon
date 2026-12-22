// SPDX-License-Identifier: AGPL-3.0-or-later
// Show notes are publisher HTML. Nothing of it is trusted: the text is parsed
// in an inert document and rebuilt from a short list of harmless tags. Links
// keep only an http(s) address; images, styles, scripts and every other
// attribute are dropped. Timestamps in the text become buttons (data-t = seconds).
import { t } from '../../i18n';

const KEEP = new Set(['p', 'br', 'ul', 'ol', 'li', 'strong', 'b', 'em', 'i', 'blockquote']);
const HEADING = new Set(['h1', 'h2', 'h3', 'h4']);
// Removed together with everything inside them.
const DROP = new Set(['script', 'style', 'iframe', 'frame', 'frameset', 'object', 'embed', 'applet', 'noscript', 'template', 'svg', 'math', 'head', 'title',
  'img', 'picture', 'video', 'audio', 'source', 'track', 'canvas', 'form', 'input', 'button', 'select', 'option', 'textarea', 'link', 'meta', 'base', 'map', 'area', 'dialog']);
// Unknown containers that still mean "a new line".
const BLOCK = new Set(['div', 'section', 'article', 'header', 'footer', 'aside', 'main', 'h5', 'h6', 'pre', 'tr', 'td', 'th', 'dt', 'dd', 'figcaption', 'address', 'details', 'summary']);

const TOKEN = /(https?:\/\/[^\s<>"']+)|(?:(\d{1,2}):)?(\d{1,2}):([0-5]\d)/g;

function safeHref(raw: string | null): string | null {
  if (!raw) return null;
  try {
    const u = new URL(raw.trim());
    return u.protocol === 'http:' || u.protocol === 'https:' ? u.href : null;
  } catch { return null; }
}

function anchor(href: string, text?: string): HTMLAnchorElement {
  const a = document.createElement('a');
  a.href = href;
  a.target = '_blank';
  a.rel = 'noopener noreferrer';
  if (text !== undefined) a.textContent = text;
  return a;
}

/** Text with its bare links and timestamps made tappable. */
function text(s: string, out: Node, inLink: boolean, maxSeconds: number) {
  if (inLink) { out.appendChild(document.createTextNode(s)); return; }
  let last = 0;
  TOKEN.lastIndex = 0;
  for (let m = TOKEN.exec(s); m; m = TOKEN.exec(s)) {
    let node: Node | null = null;
    let len = m[0].length;
    if (m[1]) {
      const trimmed = m[1].replace(/[.,;:!?)\]]+$/, '');
      const href = safeHref(trimmed);
      if (href) { node = anchor(href, trimmed); len = trimmed.length; }
    } else {
      const before = s[m.index - 1] ?? '', after = s.slice(m.index + len, m.index + len + 6);
      const h = m[2] ? Number(m[2]) : 0, min = Number(m[3]), sec = Number(m[4]);
      const at = h * 3600 + min * 60 + sec;
      const clockTime = /^\s?[ap]\.?m\b/i.test(after);
      if (!/[\d:.,/-]/.test(before) && !/^[\d:]/.test(after) && !clockTime && (m[2] ? min < 60 : true) && (!maxSeconds || at < maxSeconds)) {
        const b = document.createElement('button');
        b.type = 'button';
        b.className = 'ts';
        b.dataset.t = String(at);
        b.textContent = m[0];
        b.setAttribute('aria-label', t('episode.notes.a11y.playFrom', { time: m[0] }));
        node = b;
      }
    }
    if (!node) continue;
    if (m.index > last) out.appendChild(document.createTextNode(s.slice(last, m.index)));
    out.appendChild(node);
    last = m.index + len;
    TOKEN.lastIndex = last;
  }
  if (last < s.length) out.appendChild(document.createTextNode(s.slice(last)));
}

function walk(from: Node, out: Node, inLink: boolean, maxSeconds: number) {
  for (const n of Array.from(from.childNodes)) {
    if (n.nodeType === Node.TEXT_NODE) { text(n.nodeValue ?? '', out, inLink, maxSeconds); continue; }
    if (n.nodeType !== Node.ELEMENT_NODE) continue; // comments, processing instructions
    const tag = (n as Element).localName;
    if (DROP.has(tag)) continue;
    let el: HTMLElement | null = null;
    let link = inLink;
    if (KEEP.has(tag)) el = document.createElement(tag);
    else if (HEADING.has(tag)) { el = document.createElement('div'); el.className = 'nh'; }
    else if (BLOCK.has(tag)) el = document.createElement('p');
    else if (tag === 'a' && !inLink) {
      const href = safeHref((n as Element).getAttribute('href'));
      if (href) { el = anchor(href); link = true; }
    }
    if (!el) { walk(n, out, link, maxSeconds); continue; } // unknown tag: keep its text only
    walk(n, el, link, maxSeconds);
    if (tag !== 'br' && !el.textContent?.trim()) continue; // emptied by the clean-up
    out.appendChild(el);
  }
}

/** Sanitised show notes, ready to insert. `plain` is true when the notes had no markup. */
export function notes(html: string, maxSeconds = 0): { nodes: DocumentFragment; plain: boolean; empty: boolean } {
  const doc = new DOMParser().parseFromString(html, 'text/html');
  const out = document.createDocumentFragment();
  walk(doc.body, out, false, maxSeconds);
  while (out.firstChild && (out.firstChild as Element).localName === 'br') out.removeChild(out.firstChild);
  const plain = !Array.from(out.childNodes).some((n) => n.nodeType === Node.ELEMENT_NODE && !['a', 'button', 'b', 'i', 'em', 'strong'].includes((n as Element).localName));
  return { nodes: out, plain, empty: !out.textContent?.trim() };
}

/**
 * A fediverse comment. The server already allows only a, p, br and span; this
 * rebuilds it again on the device (links http(s) only, opening in a new tab;
 * Mastodon's "invisible" and "ellipsis" spans shorten long links).
 */
export function comment(html: string): DocumentFragment {
  const doc = new DOMParser().parseFromString(html, 'text/html');
  const out = document.createDocumentFragment();
  const copy = (from: Node, to: Node, inLink: boolean) => {
    for (const n of Array.from(from.childNodes)) {
      if (n.nodeType === Node.TEXT_NODE) { to.appendChild(document.createTextNode(n.nodeValue ?? '')); continue; }
      if (n.nodeType !== Node.ELEMENT_NODE) continue;
      const src = n as Element, tag = src.localName;
      if (DROP.has(tag)) continue;
      let el: HTMLElement | null = null, link = inLink;
      if (tag === 'p' || tag === 'br') el = document.createElement(tag);
      else if (tag === 'span') {
        const cls = (src.getAttribute('class') ?? '').split(/\s+/).filter((c) => c === 'invisible' || c === 'ellipsis');
        if (cls.length) { el = document.createElement('span'); el.className = cls.join(' '); }
      } else if (tag === 'a' && !inLink) {
        const href = safeHref(src.getAttribute('href'));
        if (href) { el = anchor(href); link = true; }
      }
      if (!el) { copy(n, to, link); continue; }
      copy(n, el, link);
      to.appendChild(el);
    }
  };
  copy(doc.body, out, false);
  return out;
}
