// @vitest-environment happy-dom
import { describe, it, expect } from 'vitest';
import { altText, createBody, isName, previewUrl, quoteFrom, shareParams, trimQuote, type ShareRequest } from './share';

const ep = { id: 42, title: 'Episode 280: "Cridle Tickle"', show_id: 7, show_title: 'Podcasting 2.0', number: 280 };

describe('trimQuote', () => {
  it('keeps a short quote, whitespace collapsed', () => {
    expect(trimQuote('  I didn’t  understand\nthis clip economy. ')).toBe('I didn’t understand this clip economy.');
  });
  it('cuts a long one at a whole word, with an ellipsis, within the limit', () => {
    const t = 'word '.repeat(60).trim(); // 299 characters
    const out = trimQuote(t, 220);
    expect(out.length).toBeLessThanOrEqual(220);
    expect(out.endsWith('word…')).toBe(true);
    expect(out).not.toMatch(/ …$/);
  });
  it('does not end on punctuation before the ellipsis', () => {
    const t = 'aaaa, '.repeat(50);
    expect(trimQuote(t, 30)).toMatch(/a…$/);
  });
  it('exactly the limit stays as it is', () => {
    const t = 'x'.repeat(220);
    expect(trimQuote(t)).toBe(t);
  });
});

describe('shareParams and the calls', () => {
  it('episode', () => {
    expect(shareParams({ kind: 'episode', episode: ep })).toEqual({ kind: 'episode', episode_id: 42 });
  });
  it('moment: whole seconds', () => {
    expect(shareParams({ kind: 'moment', episode: ep, start: 377.8 })).toEqual({ kind: 'moment', episode_id: 42, start: 377 });
  });
  it('show: from the show, or the episode’s show', () => {
    expect(shareParams({ kind: 'show', show: { id: 9, title: 'X' } })).toEqual({ kind: 'show', show_id: 9 });
    expect(shareParams({ kind: 'show', episode: ep })).toEqual({ kind: 'show', show_id: 7 });
  });
  it('clip: a tenth of a second', () => {
    expect(shareParams({ kind: 'clip', episode: ep, start: 377.04, end: 385.26 })).toEqual({ kind: 'clip', episode_id: 42, start: 377, end: 385.3 });
  });
  it('quote: text and speaker only when given', () => {
    expect(shareParams({ kind: 'quote', episode: ep, start: 377, end: 381.5, quote: 'Hi' })).toEqual({ kind: 'quote', episode_id: 42, start: 377, end: 381.5, quote: 'Hi' });
    expect(shareParams({ kind: 'quote', episode: ep, start: 1, end: 2, quote: 'Hi', speaker: 'Adam Curry' }).speaker).toBe('Adam Curry');
  });
  it('preview URL and create body', () => {
    const r: ShareRequest = { kind: 'quote', episode: ep, start: 377, end: 381, quote: 'A & B?', speaker: 'Dave' };
    const u = new URL(previewUrl(r, 'square', 'dark'), 'http://x');
    expect(u.pathname).toBe('/api/shares/preview.png');
    expect(Object.fromEntries(u.searchParams)).toEqual({ kind: 'quote', episode_id: '42', start: '377', end: '381', quote: 'A & B?', speaker: 'Dave', format: 'square', theme: 'dark' });
    expect(createBody({ kind: 'episode', episode: ep }, 'light')).toEqual({ kind: 'episode', episode_id: 42, theme: 'light' });
  });
});

describe('quoteFrom (a transcript selection)', () => {
  const segs = [
    { start: 365, end: 377, text: 'open RSS, you know, OK, that I speak with glee.', speaker: 'Speaker 1' },
    { start: 377, end: 382, text: 'I didn’t understand this clip economy that Sam was talking about.', speaker: 'Adam Curry' },
    { start: 382, end: 385, text: 'And I said, where are these clips being shared?', speaker: 'Adam Curry' },
  ];
  it('one line, part of it: widened to whole words', () => {
    const q = quoteFrom(segs, { i: 1, off: 4 }, { i: 1, off: 21 })!; // "d’t understand t"
    expect(q.text).toBe('didn’t understand this');
    expect([q.start, q.end, q.speaker]).toEqual([377, 382, 'Adam Curry']);
  });
  it('across lines, in either direction', () => {
    const q = quoteFrom(segs, { i: 2, off: 10 }, { i: 1, off: 0 })!;
    expect(q.text).toBe('I didn’t understand this clip economy that Sam was talking about. And I said,');
    expect([q.start, q.end]).toEqual([377, 385]);
  });
  it('no speaker when the lines have different ones, or only a label', () => {
    expect(quoteFrom(segs, { i: 0, off: 0 }, { i: 1, off: 5 })!.speaker).toBeUndefined();
    expect(quoteFrom(segs, { i: 0, off: 0 }, { i: 0, off: 8 })!.speaker).toBeUndefined();
  });
  it('trims to 220 characters, keeping the whole passage for Copy', () => {
    const long = [{ start: 0, end: 60, text: 'many words here '.repeat(30) }];
    const q = quoteFrom(long, { i: 0, off: 0 }, { i: 0, off: 9999 })!;
    expect(q.text.length).toBeLessThanOrEqual(220);
    expect(q.text.endsWith('…')).toBe(true);
    expect(q.full.length).toBeGreaterThan(400);
  });
  it('nothing selected', () => {
    expect(quoteFrom(segs, { i: 1, off: 3 }, { i: 1, off: 3 })).toBeNull();
  });
});

describe('isName and altText', () => {
  it('labels are not names', () => {
    expect(isName('Speaker 2')).toBe(false);
    expect(isName('SPEAKER_01')).toBe(false);
    expect(isName('')).toBe(false);
    expect(isName('Dave Jones')).toBe(true);
  });
  it('reads like the card', () => {
    expect(altText({ kind: 'moment', episode: ep, start: 377 })).toBe('Episode 280 of Podcasting 2.0, from 6:17');
    expect(altText({ kind: 'episode', episode: { ...ep, number: undefined, title: 'Cooking' } })).toBe('“Cooking” of Podcasting 2.0');
    expect(altText({ kind: 'clip', episode: ep, start: 377, end: 385 })).toBe('Clip from Episode 280 of Podcasting 2.0, 6:17 to 6:25');
    expect(altText({ kind: 'quote', episode: ep, start: 377, end: 380, quote: 'Hi', speaker: 'Dave' })).toBe('Quote from Episode 280 of Podcasting 2.0, Dave at 6:17: “Hi”');
  });
});

describe('handOff', () => {
  const s = { id: 'q7Lm2Rt0', url: 'https://app.phon.fm/s/q7Lm2Rt0', images: { og: 'a', square: 'b', story: 'c' } };
  const file = new File(['x'], 'phon-q7Lm2Rt0.png', { type: 'image/png' });
  const nav = navigator as any;
  it('image and link together when files can be shared', async () => {
    let got: any;
    nav.canShare = (d: any) => !!d.files; nav.share = async (d: any) => { got = d; };
    const { handOff } = await import('./share');
    expect(await handOff(s, file, 'T')).toBe('shared');
    expect(got.files[0].name).toBe('phon-q7Lm2Rt0.png');
    expect([got.url, got.title]).toEqual([s.url, 'T']);
  });
  it('the link alone when files cannot be shared; a cancelled sheet is quiet', async () => {
    let got: any;
    nav.canShare = () => false; nav.share = async (d: any) => { got = d; };
    const { handOff } = await import('./share');
    expect(await handOff(s, file, 'T')).toBe('shared');
    expect(got).toEqual({ url: s.url, title: 'T' });
    nav.share = async () => { throw new DOMException('x', 'AbortError'); };
    expect(await handOff(s, null, 'T')).toBe('cancelled');
  });
  it('copies the link without the Web Share API', async () => {
    let copied = '';
    delete nav.share; delete nav.canShare;
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async (t: string) => { copied = t; } }, configurable: true });
    const { handOff } = await import('./share');
    const { toast } = await import('./state');
    expect(await handOff(s, file, 'T')).toBe('copied');
    expect(copied).toBe(s.url);
    expect(toast()?.text).toBe('Link copied');
  });
});
