// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  autoHeld, askBeforeManual, wifiHeld, streamHeld, canTell, type Connection,
  DOWNLOAD_KEY, STREAM_KEY, resetForTests, supported, downloadOnCellular, streamOnCellular,
  setDownloadOnCellular, setStreamOnCellular, streamWaits, allowStream, autoWaits, manualAsks, onConnectionChange,
} from './cellular';
import { heldOnCellular, type Download } from './downloads';

const cell: Connection = { type: 'cellular' }, wifi: Connection = { type: 'wifi' };
const saver: Connection = { type: 'cellular', saveData: true };

describe('the rules (pure)', () => {
  it('only a browser reporting a connection type can tell (iOS Safari, Firefox: no)', () => {
    expect(canTell(undefined)).toBe(false);
    expect(canTell({ saveData: false })).toBe(false); // a speed estimate alone is not enough
    expect(canTell(wifi)).toBe(true);
  });
  it('automatic downloads wait on cellular unless Download on cellular is on', () => {
    expect(autoHeld(cell, false)).toBe(true);
    expect(autoHeld(cell, true)).toBe(false);
    expect(autoHeld(wifi, false)).toBe(false);
    expect(autoHeld(undefined, false)).toBe(false); // cannot tell: nothing changes
  });
  it('the data saver also holds automatic downloads on cellular', () => {
    expect(autoHeld(saver, true)).toBe(true);
    expect(autoHeld({ type: 'wifi', saveData: true }, true)).toBe(false);
  });
  it('a Download tapped by hand asks on cellular with the setting off', () => {
    expect(askBeforeManual(cell, false)).toBe(true);
    expect(askBeforeManual(cell, true)).toBe(false);
    expect(askBeforeManual(wifi, false)).toBe(false);
  });
  it('Wait for Wi-Fi waits on cellular only', () => {
    expect(wifiHeld(cell)).toBe(true);
    expect(wifiHeld(wifi)).toBe(false);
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
    expect(autoWaits()).toBe(true);
    expect(streamWaits(1, false)).toBe(false);
    setDownloadOnCellular(true); setStreamOnCellular(false);
    expect(autoWaits()).toBe(false);
    expect(streamWaits(1, false)).toBe(true);
    expect(localStorage.getItem(DOWNLOAD_KEY)).toBe('1');
    expect(localStorage.getItem(STREAM_KEY)).toBe('0');
  });
  it('settings are shown only where the type exists', () => {
    expect(supported()).toBe(true);
    delete (navigator as any).connection;
    expect(supported()).toBe(false);
  });
  it('automatic download held on cellular, released on Wi-Fi', () => {
    expect(autoWaits()).toBe(true);
    conn.type = 'wifi';
    expect(autoWaits()).toBe(false);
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
  const both = { auto: true, wifi: true }, onlyWifi = { auto: false, wifi: true }, none = { auto: false, wifi: false };
  it('automatic waits, hand-tapped goes on', () => {
    expect(heldOnCellular(d(), both)).toBe(true);
    expect(heldOnCellular(d({ manual: true }), both)).toBe(false);
  });
  it('hand-tapped with Wait for Wi-Fi waits even when Download on cellular is on', () => {
    expect(heldOnCellular(d({ manual: true, wifi: true }), onlyWifi)).toBe(true);
    expect(heldOnCellular(d({ manual: true, wifi: true }), none)).toBe(false);
  });
  it('the rendition replacing a stored original is automatic, even for a hand-tapped download', () => {
    expect(heldOnCellular(d({ manual: true, replaces: '/a' }), both)).toBe(true);
  });
  it('nothing waits on Wi-Fi', () => {
    expect(heldOnCellular(d(), none)).toBe(false);
  });
});
