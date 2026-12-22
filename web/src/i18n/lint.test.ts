// SPDX-License-Identifier: AGPL-3.0-or-later
// No hard-coded user-visible English: every text node, every literal
// aria-label/title/placeholder/alt/label, every string shown straight from a
// JSX expression, and every literal toast or confirm() text must come from
// the catalog via t(). Parsed with rolldown's oxc parser (Vite's own), no new tools.
// A line (or the line above it) marked `i18n-ignore` is skipped: keep that rare.
import { describe, expect, it } from 'vitest';
import { parseAst } from 'rolldown/parseAst';
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative } from 'node:path';

const SRC = join(__dirname, '..');
// Debug-only or non-UI modules: their text is for developers.
const SKIP = [/\.test\.tsx?$/, /^i18n\//, /^debuglog\.ts$/, /^livelevel\.ts$/, /^platform\//];
/** Brand and product names, units and symbols that read the same in every language. */
export const ALLOW = new Set([
  'Phon', 'Claude', 'Anthropic', 'Desert Ant Labs', 'Voz', 'Ear', 'Who', 'OPML', 'RSS', 'AAC', 'Opus', 'AirPlay', 'TestFlight',
  'Podcast Index', 'LUFS', 'Hz', 'kbps', 'A', 'iPhone', 'iPad', 'Mac',
]);
// Attributes and props that are shown or spoken.
const UI_ATTR = /^(aria-label|aria-description|aria-valuetext|aria-roledescription|title|placeholder|alt|label|text|hint|sub|caption|heading|subtitle|empty|note|detail|description|message|confirm)$/;
const LETTER = /\p{L}/u;

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    return statSync(p).isDirectory() ? files(p) : /\.tsx?$/.test(f) ? [p] : [];
  });
}

type Hit = { at: string; text: string };

export function scan(path: string): Hit[] {
  const src = readFileSync(path, 'utf8');
  const lines = src.split('\n');
  const starts = [0];
  for (let i = 0; i < src.length; i++) if (src[i] === '\n') starts.push(i + 1);
  const lineOf = (pos: number) => { let lo = 0, hi = starts.length - 1; while (lo < hi) { const m = (lo + hi + 1) >> 1; if (starts[m] <= pos) lo = m; else hi = m - 1; } return lo + 1; };
  const rel = relative(SRC, path);
  const hits: Hit[] = [];
  const hit = (node: any, text: string) => {
    const s = text.replace(/\s+/g, ' ').trim();
    if (!s || !LETTER.test(s) || ALLOW.has(s)) return;
    const ln = lineOf(node.start);
    if (/i18n-ignore/.test(lines[ln - 1] ?? '') || /i18n-ignore/.test(lines[ln - 2] ?? '')) return;
    hits.push({ at: `${rel}:${ln}`, text: s });
  };
  // Strings that end up on screen from an expression: through ternaries, && / ||, + and templates.
  const shown = (e: any): void => {
    if (!e) return;
    switch (e.type) {
      case 'Literal': if (typeof e.value === 'string') hit(e, e.value); break;
      case 'TemplateLiteral': hit(e, e.quasis.map((q: any) => q.value.cooked ?? '').join(' ')); e.expressions.forEach(shown); break;
      case 'ConditionalExpression': shown(e.consequent); shown(e.alternate); break;
      case 'LogicalExpression': shown(e.left); shown(e.right); break;
      case 'BinaryExpression': if (e.operator === '+') { shown(e.left); shown(e.right); } break;
      case 'ParenthesizedExpression': case 'TSAsExpression': case 'TSNonNullExpression': shown(e.expression); break;
    }
  };
  const visit = (n: any, parent: any) => {
    if (!n || typeof n !== 'object') return;
    if (Array.isArray(n)) { n.forEach((c) => visit(c, parent)); return; }
    if (typeof n.type !== 'string') return;
    if (n.type === 'JSXText') hit(n, n.value);
    else if (n.type === 'JSXAttribute') {
      const name = n.name?.type === 'JSXIdentifier' ? n.name.name : '';
      if (UI_ATTR.test(name)) {
        if (n.value?.type === 'Literal') hit(n.value, String(n.value.value));
        else if (n.value?.type === 'JSXExpressionContainer') shown(n.value.expression);
      }
    } else if (n.type === 'JSXExpressionContainer' && parent && (parent.type === 'JSXElement' || parent.type === 'JSXFragment')) {
      shown(n.expression);
    } else if (n.type === 'CallExpression') {
      const callee = n.callee?.type === 'Identifier' ? n.callee.name : n.callee?.type === 'MemberExpression' ? n.callee.property?.name : '';
      if (callee === 'confirm' || callee === 'alert' || callee === 'prompt') shown(n.arguments?.[0]);
      if (callee === 'showToast' && n.arguments?.[0]?.type === 'ObjectExpression')
        for (const p of n.arguments[0].properties) if (p.key?.name === 'text') shown(p.value);
    }
    for (const k of Object.keys(n)) if (k !== 'start' && k !== 'end' && k !== 'type') visit(n[k], n);
  };
  visit(parseAst(src, { lang: path.endsWith('x') ? 'tsx' : 'ts' }, path), null);
  return hits;
}

describe('no hard-coded UI text', () => {
  const all = files(SRC).filter((p) => !SKIP.some((r) => r.test(relative(SRC, p))));
  it('finds the source', () => expect(all.length).toBeGreaterThan(50));
  it('every visible string comes from the catalog', () => {
    const hits = all.flatMap(scan);
    if (hits.length) console.log(hits.map((h) => `${h.at}\t${h.text}`).join('\n'));
    expect(hits.length, `${hits.length} hard-coded strings (listed above); move them to i18n/en`).toBe(0);
  });
  it('catches what it should', () => {
    const p = join(SRC, 'i18n', 'fixtures', 'lint-sample.tsx');
    expect(scan(p).map((h) => h.text)).toEqual(['Hello there', 'Close it', 'Type here', 'Played', 'Unplayed', 'Saved', 'Really?', 'Count:']);
  });
});
