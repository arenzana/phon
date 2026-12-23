// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  downloadHeld, askBeforeManual, streamHeld, canTell, type Connection,
  DOWNLOAD_KEY, STREAM_KEY, resetForTests, supported, downloadOnCellular, streamOnCellular,
  setDownloadOnCellular, setStreamOnCellular, streamWaits, allowStream, downloadWaits, manualAsks, onConnectionChange,
} from './cellular';
import { heldOnCellular, type Download } from './downloads';

const cell: Connection = { type: 'cellular' }, wifi: Connection = { type: 'wifi' };
const saver: Connection = { type: 'cellular', saveData: true };

describe('the rules (pure)', () => {
  it('only a browser reporting a connection type can tell (iOS Safari, Firefox: no)', () => {
    expect(canTell(undefined)).toBe(false);
    expect(canTell({ saveData: true })).toBe(false); // no type: nothing changes, data saver or not
    expect(canTell(wifi)).toBe(true);
  });
  it('downloads wait on cellular unless Download on cellular is on', () => {
    expect(downloadHeld(cell, false)).toBe(true);
    expect(downloadHeld(cell, true)).toBe(false);
    expect(downloadHeld(wifi, false)).toBe(false);
    expect(downloadHeld(undefined, false)).toBe(false);
    expect(downloadHeld({ saveData: true }, false)).toBe(false);
  });
  it('the data saver counts as cellular, and Download on cellular lets it through (native Low Data Mode)', () => {
    expect(downloadHeld({ type: 'wifi', saveData: true }, false)).toBe(true);
    expect(downloadHeld(saver, true)).toBe(false);
  });
  it('a Download tapped by hand asks in the same case', () => {
    expect(askBeforeManual(cell, false)).toBe(true);
    expect(askBeforeManual(cell, true)).toBe(false);
    expect(askBeforeManual(wifi, false)).toBe(false);
  });
  it('streaming waits on cellular with Stream on cellular off, unless downloaded or allowed', () => {
    expect(streamHeld(cell, false, false, false)).toBe(true);
    expect(streamHeld(cell, true, false, false)).toBe(false);
    expect(streamHeld(cell, false, true, false)).toBe(false);
    expect(streamHeld(cell, false, false, true)).toBe(false);
    expect(streamHeld(wifi, false, false, false)).toBe(false);
  });
});

describe('with a mocked navigator.connection', () => {
  let conn: Connection & { fire: () => void; listeners: (() => void)[] };
  beforeEach(() => {
    localStorage.clear();
    const listeners: (() => void)[] = [];
    conn = { type: 'cellular', listeners, addEventListener: (_t, fn) => listeners.push(fn), fire: () => listeners.forEach((f) => f()) };
    Object.defineProperty(navigator, 'connection', { value: conn, configurable: true });
    resetForTests();
  });
  afterEach(() => { delete (navigator as any).connection; resetForTests(); });

  it('defaults: Download on cellular off, Stream on cellular on; per device in localStorage', () => {
    expect(downloadOnCellular()).toBe(false);
    expect(streamOnCellular()).toBe(true);
    expect(downloadWaits()).toBe(true);
    expect(streamWaits(1, false)).toBe(false);
    setDownloadOnCellular(true); setStreamOnCellular(false);
    expect(downloadWaits()).toBe(false);
    expect(streamWaits(1, false)).toBe(true);
    expect(localStorage.getItem(DOWNLOAD_KEY)).toBe('1');
    expect(localStorage.getItem(STREAM_KEY)).toBe('0');
  });
  it('settings are shown only where the type exists', () => {
    expect(supported()).toBe(true);
    delete (navigator as any).connection;
    expect(supported()).toBe(false);
  });
  it('downloads held on cellular, released on Wi-Fi', () => {
    expect(downloadWaits()).toBe(true);
    conn.type = 'wifi';
    expect(downloadWaits()).toBe(false);
  });
  it('Play anyway allows that episode only', () => {
    setStreamOnCellular(false);
    expect(streamWaits(7, false)).toBe(true);
    allowStream(7);
    expect(streamWaits(7, false)).toBe(false);
    expect(streamWaits(8, false)).toBe(true);
    expect(streamWaits(8, true)).toBe(false); // downloaded plays
  });
  it('changing the setting tells listeners (the queue re-checks what may run)', () => {
    const fn = vi.fn();
    const off = onConnectionChange(fn);
    setDownloadOnCellular(true);
    expect(fn).toHaveBeenCalledTimes(1);
    expect(manualAsks()).toBe(false);
    off();
  });
});

describe('heldOnCellular (which downloads wait)', () => {
  const d = (p: Partial<Download> = {}): Download => ({ episode_id: 1, show_id: 1, url: '', bytes: 0, state: 'queued', at: 0, ...p });
  it('on cellular with the setting off, automatic and hand-tapped alike wait (native: a hand download started on Wi-Fi does not go onto cellular)', () => {
    expect(heldOnCellular(d(), true)).toBe(true);
    expect(heldOnCellular(d({ manual: true }), true)).toBe(true);
  });
  it('one the user said Download to goes on', () => {
    expect(heldOnCellular(d({ manual: true, cellular: true }), true)).toBe(false);
  });
  it('the rendition replacing a stored original is a new automatic download: it waits', () => {
    expect(heldOnCellular(d({ manual: true, cellular: true, replaces: '/a' }), true)).toBe(true);
  });
  it('nothing waits otherwise', () => {
    expect(heldOnCellular(d(), false)).toBe(false);
  });
});
