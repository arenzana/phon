// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it, vi } from 'vitest';
import { createSignal } from 'solid-js';

const [phone, setPhone] = createSignal(true);
vi.mock('../../phone', () => ({ phoneWidth: () => phone(), PHONE_QUERY: '(max-width: 599.98px)' }));

class FakeAudio {
  src = ''; muted = false; volume = 1; playbackRate = 1; currentTime = 0; readyState = 0; paused = true; preload = '';
  addEventListener() {} removeEventListener() {} load() {} removeAttribute() {} pause() {}
  play() { return Promise.resolve(); }
}
vi.stubGlobal('Audio', FakeAudio);
const mem = new Map<string, string>();
vi.stubGlobal('localStorage', { getItem: (k: string) => mem.get(k) ?? null, setItem: (k: string, v: string) => void mem.set(k, String(v)), removeItem: (k: string) => void mem.delete(k), key: () => null, get length() { return mem.size; }, clear: () => mem.clear() });
vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})));
vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));

// What a screen reader meets follows the DOM order.
const before = (a: Element, b: Element) => !!(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);

describe('full player reading order', () => {
  it('phone: controls, then the chapter row, then the timeline', async () => {
    setPhone(true);
    const { render } = await import('@solidjs/web');
    const { PlayerControls } = await import('./Controls');
    const host = document.createElement('div');
    document.body.append(host);
    const dispose = render(() => <PlayerControls />, host);
    const slider = host.querySelector('[role="slider"]')!;
    const play = host.querySelector('button[aria-label="Play"]')!;
    const sound = host.querySelector('a[aria-label^="Sound"]')!;
    // The chapter row holds the elapsed and remaining times.
    const remaining = [...host.querySelectorAll('span')].find((s) => s.textContent?.startsWith('−'))!;
    expect(before(host.querySelector('a[aria-label="Transcript"]')!, play)).toBe(true);
    expect(before(play, sound)).toBe(true);
    expect(before(sound, remaining)).toBe(true);
    expect(before(remaining, slider)).toBe(true);
    // Hit area: 14 over the bar, 4 under, 14 past each end. (px literals here
    // go through the same px-to-rem step as the component.)
    expect((slider as HTMLElement).style.padding).toBe('14px 14px 4px');
    dispose();
    host.remove();
  });

  it('wider than a phone: timeline, chapter row, controls, as before', async () => {
    setPhone(false);
    const { render } = await import('@solidjs/web');
    const { PlayerControls } = await import('./Controls');
    const host = document.createElement('div');
    document.body.append(host);
    const dispose = render(() => <PlayerControls />, host);
    const slider = host.querySelector('[role="slider"]')!;
    const play = host.querySelector('button[aria-label="Play"]')!;
    expect(before(slider, play)).toBe(true);
    expect((play as HTMLElement).style.width).toBe('69px');
    dispose();
    host.remove();
  });

  it('phone: Play is 15% larger (69 → 79.35 px)', async () => {
    setPhone(true);
    const { render } = await import('@solidjs/web');
    const { PlayerControls } = await import('./Controls');
    const host = document.createElement('div');
    const dispose = render(() => <PlayerControls />, host);
    expect((host.querySelector('button[aria-label="Play"]') as HTMLElement).style.width).toBe('79.35px');
    dispose();
  });
});
