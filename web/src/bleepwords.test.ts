// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
// The app's own import order (main.tsx -> App -> state, which reaches the
// player through its imports while state.ts is still loading). A player
// effect created at module scope must not read me() before state.ts has
// finished: it used to throw "me is not a function" at load, and changing
// the bleep words never fetched the analysis again.
import { describe, expect, it, vi } from 'vitest';

const errors: unknown[] = [];
vi.spyOn(console, 'error').mockImplementation((...a) => { errors.push(a); });
process.on('uncaughtException', (e) => errors.push(e));
const asked: string[] = [];
const json = (v: unknown) => Promise.resolve(new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } }));
vi.stubGlobal('fetch', vi.fn((url: string) => {
  const u = String(url);
  asked.push(u);
  if (u.includes('/audio/status')) return json({ state: 'ready', analysis: true });
  if (u.endsWith('/analysis')) return json({ word_spans: [] });
  return new Promise(() => {});
}));
vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));

describe('bleep words', () => {
  it('loads in the app order without errors, and new bleep words refetch the analysis', async () => {
    const state = await import('./state');
    const player = await import('./player');
    const { flush } = await import('solid-js');
    await new Promise((r) => setTimeout(r, 0));
    expect(errors.map(String).filter((e) => /is not a function|before initialization/.test(e))).toEqual([]);

    state.setMe({ id: 1, name: 'a', is_admin: false, theme: 'paper', accent: '', icon: 'dark', settings: {}, seq: 1, created_at: 0 } as any);
    flush();
    await player.load({ id: 42, show_id: 1, title: 't', show_title: 's', duration: 3600, position: 0, state: 'queued', has_audio: true } as any, { autoplay: false });
    const analysis = () => asked.filter((u) => u.endsWith('/api/episodes/42/analysis')).length;
    for (let i = 0; i < 20 && analysis() === 0; i++) await new Promise((r) => setTimeout(r, 10));
    expect(analysis()).toBe(1); // fetched once with the status
    await new Promise((r) => setTimeout(r, 10));
    state.setMe({ ...state.me()!, settings: { audio: { bleep_words: ['heck'] } } } as any);
    flush();
    await new Promise((r) => setTimeout(r, 0));
    for (let i = 0; i < 20 && analysis() < 2; i++) await new Promise((r) => setTimeout(r, 10));
    expect(analysis()).toBe(2); // and again for the new words
  });
});
