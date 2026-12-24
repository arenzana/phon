// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it, vi } from 'vitest';
import { createSignal, flush } from 'solid-js';

const [downloads, setDownloads] = createSignal<Record<number, any>>({});
const [cur, setCur] = createSignal<any>(null);
const [pos, setPos] = createSignal(0);
vi.mock('../platform', () => ({ platform: { downloads: { list: () => downloads(), isDownloaded: (id: number) => downloads()[id]?.state === 'done' } } }));
vi.mock('../player', () => ({ current: () => cur(), position: () => pos() }));

const ep = (o: object = {}) => ({ id: 7, show_id: 1, show_title: 'Show', title: 'Ep', published_at: Date.now(), duration: 3600, position: 0, state: 'queued', image_url: '', kind: 'full', ...o }) as any;

describe('listening progress (design C, as the native app)', () => {
  it('counts as started only between 0 and the duration, and not when played', async () => {
    const { listenOf } = await import('./ListenMeta');
    expect(listenOf(ep())).toBeNull();
    expect(listenOf(ep({ position: 3600 }))).toBeNull();
    expect(listenOf(ep({ position: 1200, state: 'played' }))).toBeNull();
    expect(listenOf(ep({ position: 1200, duration: 0 }))).toBeNull();
    expect(listenOf(ep({ position: 900 }))).toEqual({ left: 2700, frac: 0.25 });
    // The episode playing now follows the live position.
    setCur({ id: 7 }); setPos(1800); flush();
    expect(listenOf(ep({ position: 900 }))!.frac).toBe(0.5);
    setCur(null); setPos(0); flush();
  });

  it('formats the time left: narrow on screen, full units read out, at least a minute', async () => {
    const { leftText, leftSpoken, playedPct } = await import('./ListenMeta');
    expect(leftText(37 * 60)).toBe('37m left');
    expect(leftText(89 * 60 + 10)).toBe('1h 29m left');
    expect(leftText(20)).toBe('1m left');
    expect(leftSpoken(37 * 60)).toBe('37 minutes left');
    expect(leftSpoken(89 * 60)).toBe('1 hour, 29 minutes left');
    expect(leftSpoken(60 * 60)).toBe('1 hour left');
    expect([playedPct(0.001), playedPct(0.6), playedPct(0.996)]).toEqual([1, 60, 99]);
  });

  it('shows the ring with the arrow once downloaded, the play triangle when streamed, nothing while downloading', async () => {
    const { ringGlyph } = await import('./ListenMeta');
    setDownloads({}); flush();
    expect(ringGlyph(7)).toBe('streamed');
    for (const state of ['queued', 'preparing', 'downloading', 'paused', 'failed']) {
      setDownloads({ 7: { id: 7, state, bytes: 10, received: 5 } }); flush();
      expect(ringGlyph(7), state).toBeNull();
    }
    setDownloads({ 7: { id: 7, state: 'done', bytes: 10, received: 10 } }); flush();
    expect(ringGlyph(7)).toBe('downloaded');
    setDownloads({}); flush();
  });

  it('renders "x left" first, one read-out, and today\'s line for unstarted episodes', async () => {
    const { render } = await import('@solidjs/web');
    const { ListenMeta } = await import('./ListenMeta');
    const host = document.createElement('div');
    document.body.append(host);
    const [e, setE] = createSignal(ep({ position: 1440, published_at: Date.now() - 10 * 86400e3 }));
    const dispose = render(() => <ListenMeta episode={e()} meta="Sat · 1h" />, host);
    const visible = () => host.querySelector('[aria-hidden="true"].ellipsis')?.textContent;
    const spoken = () => host.querySelector('.sr-only')?.textContent;
    expect(visible()).toMatch(/^36m left · \S/);
    expect(spoken()).toMatch(/^36 minutes left, 40% played, \S/);
    expect(host.querySelector('svg[data-ring="streamed"]')).not.toBeNull();
    // Downloaded: the arrow, and "Downloaded" first.
    setDownloads({ 7: { id: 7, state: 'done', bytes: 10, received: 10 } }); flush();
    expect(host.querySelector('svg[data-ring="downloaded"]')).not.toBeNull();
    expect(spoken()).toMatch(/^Downloaded, 36 minutes left, 40% played/);
    // Downloading: no ring, the text stays.
    setDownloads({ 7: { id: 7, state: 'downloading', bytes: 10, received: 5 } }); flush();
    expect(host.querySelector('svg[data-ring]')).toBeNull();
    expect(visible()).toMatch(/36m left/);
    // Today: no date.
    setDownloads({}); flush();
    setE(ep({ position: 1440 })); flush();
    expect(visible()).toBe('36m left');
    // Not started: the row's usual line, no ring, no read-out.
    setE(ep()); flush();
    expect(host.textContent).toBe('Sat · 1h');
    expect(host.querySelector('svg[data-ring]')).toBeNull();
    dispose();
  });

  it('draws the arc from 12 o\'clock with at least 3% showing', async () => {
    const { render } = await import('@solidjs/web');
    const { ListenRing, RING } = await import('./ListenMeta');
    const host = document.createElement('div');
    const dispose = render(() => <ListenRing frac={0.005} glyph="streamed" />, host);
    const arc = host.querySelectorAll('circle')[1];
    const w = RING.size * RING.stroke, C = 2 * Math.PI * ((RING.size - w) / 2);
    expect(parseFloat(arc.getAttribute('stroke-dasharray')!)).toBeCloseTo(C * 0.03, 3);
    expect(arc.getAttribute('transform')).toBe('rotate(-90 8.5 8.5)');
    expect(arc.getAttribute('stroke')).toBe('var(--accent-line)');
    expect(arc.getAttribute('stroke-linecap')).toBe('round');
    dispose();
  });
});
