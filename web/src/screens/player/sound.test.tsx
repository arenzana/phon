// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest';

class FakeAudio {
  src = ''; muted = false; volume = 1; playbackRate = 1; currentTime = 0; readyState = 0; paused = true; preload = '';
  addEventListener() {} removeEventListener() {} load() {} removeAttribute() {} pause() {}
  play() { return Promise.resolve(); }
}
vi.stubGlobal('Audio', FakeAudio);
const mem = new Map<string, string>();
vi.stubGlobal('localStorage', { getItem: (k: string) => mem.get(k) ?? null, setItem: (k: string, v: string) => void mem.set(k, String(v)), removeItem: (k: string) => void mem.delete(k), key: () => null, get length() { return mem.size; }, clear: () => mem.clear() });
vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));

// Every request the controls make, by method, path and body. Nothing answers but PATCH.
const sent: { method: string; path: string; body: any }[] = [];
vi.stubGlobal('fetch', vi.fn((url: string, init?: RequestInit) => {
  const method = init?.method ?? 'GET';
  const body = init?.body ? JSON.parse(String(init.body)) : undefined;
  sent.push({ method, path: String(url), body });
  if (method === 'PATCH' && String(url) === '/api/me') return Promise.resolve(new Response(JSON.stringify({ id: 1, settings: { sound_processing: true, skip_silences: false, ...(body?.settings_patch ?? {}) } }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
  if (method === 'PATCH') return Promise.resolve(new Response(JSON.stringify({ id: 5, ...body }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
  return new Promise(() => {});
}));

const patches = () => sent.filter((s) => s.method === 'PATCH');
/** Every key any PATCH wrote, settings_patch keys included. */
const writtenKeys = () => patches().flatMap((p) => [...Object.keys(p.body ?? {}).filter((k) => k !== 'settings_patch' && k !== 'settings_at' && k !== 'at'), ...Object.keys(p.body?.settings_patch ?? {})]);

describe('Sound processing and Skip silences write only their own fields', () => {
  beforeEach(async () => {
    sent.length = 0;
    const state = await import('../../state');
    state.setMe({ id: 1, settings: { sound_processing: true, skip_silences: false, audio: { clarity: true } } } as any);
    state.setLibrary([{ id: 5, title: 's', audio: { hum: 'auto', trim: true }, sound_processing: null, skip_silences: null } as any]);
    (await import('solid-js')).flush();
  });

  it('a followed show: the show field, null for Default, never audio', async () => {
    const { setShowSound, soundEffective, soundOwn } = await import('./sound');
    await setShowSound(5, 'sound_processing', false);
    await setShowSound(5, 'skip_silences', true);
    await setShowSound(5, 'skip_silences', null);
    // each show patch carries when it was made, for a server that sees an older one late
    expect(patches().every((p) => typeof p.body.at === 'number')).toBe(true);
    expect(patches().map((p) => { const { at: _at, ...rest } = p.body; return [p.path, rest]; })).toEqual([
      ['/api/shows/5', { sound_processing: false }],
      ['/api/shows/5', { skip_silences: true }],
      ['/api/shows/5', { skip_silences: null }],
    ]);
    expect(soundEffective(5, 'sound_processing')).toBe(false);
    expect(soundOwn(5, 'skip_silences')).toBe(null);
    expect(soundEffective(5, 'skip_silences')).toBe(false); // the default
  });

  it('a show not followed: the default instead, per key', async () => {
    const { setShowSound } = await import('./sound');
    await setShowSound(99, 'skip_silences', true);
    expect(patches().map((p) => [p.path, p.body.settings_patch])).toEqual([['/api/me', { skip_silences: true }]]);
  });

  it('the player Sound panel and Settings › Sound', async () => {
    const { render } = await import('@solidjs/web');
    const { flush } = await import('solid-js');
    const player = await import('../../player');
    player.setCurrent({ id: 9, show_id: 5, title: 't', show_title: 's', duration: 60, position: 0 } as any);
    flush();
    const { Audio } = await import('./Audio');
    const { AudioSettings } = await import('../settings/Audio');
    const host = document.createElement('div');
    document.body.append(host);
    const dispose = render(() => <><Audio /><AudioSettings /></>, host);
    const switches = [...host.querySelectorAll<HTMLButtonElement>('[role="switch"]')];
    expect(switches.map((s) => s.getAttribute('aria-checked'))).toEqual(['true', 'false', 'true', 'false']);
    for (const s of switches) s.click();
    await new Promise((r) => setTimeout(r, 0));
    expect(writtenKeys().sort()).toEqual(['skip_silences', 'skip_silences', 'sound_processing', 'sound_processing']);
    expect(patches().map((p) => p.path).sort()).toEqual(['/api/me', '/api/me', '/api/shows/5', '/api/shows/5']);
    expect(writtenKeys()).not.toContain('audio');
    // No tiles, no Format.
    expect(host.textContent).not.toMatch(/Voice boost|Mono|Format|Trim silence/);
    dispose(); host.remove();
    player.closePlayer();
  });
});
