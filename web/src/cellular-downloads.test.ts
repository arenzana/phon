// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
// The download queue with a mocked navigator.connection: what waits for Wi-Fi,
// what goes on over cellular, and the question asked for a hand-tapped Download.
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';

const store = new Map<number, any>();
vi.mock('./idb', () => ({
  idbAll: vi.fn(async () => [...store.values()].map((v) => ({ ...v }))),
  idbGet: vi.fn(async (_s: string, id: number) => store.get(id)),
  idbDelete: vi.fn(async (_s: string, id: number) => void store.delete(id)),
  idbPut: vi.fn(async (_s: string, v: any) => void store.set(v.episode_id, { ...v })),
}));
vi.mock('./debuglog', () => ({ debug: vi.fn() }));
// A download that starts asks the server for the episode's audio status: that
// call is how these tests see it start. It fails, so the queue moves on.
const started: string[] = [];
vi.mock('./api', () => ({
  get: vi.fn(async (path: string) => { started.push(path); throw new Error('offline in tests'); }),
  post: vi.fn(async () => { throw new Error('offline in tests'); }),
}));

const listeners: (() => void)[] = [];
const conn = { type: 'cellular', saveData: false, addEventListener: (_t: string, fn: () => void) => listeners.push(fn) };
Object.defineProperty(navigator, 'connection', { value: conn, configurable: true });
const change = (type: string) => { conn.type = type; listeners.forEach((f) => f()); };

type Mod = typeof import('./downloads');
let m: Mod;
const ep = (id: number) => ({ id, show_id: 1, title: `E${id}`, show_title: 'S' }) as any;
const tick = () => new Promise((r) => setTimeout(r, 20));
const statusCalls = (id: number) => started.filter((p) => p.startsWith(`/api/episodes/${id}/`)).length;

beforeAll(async () => {
  localStorage.clear();
  m = await import('./downloads');
  await m.loadDownloads();
});
beforeEach(async () => {
  for (const id of Object.keys(m.downloads())) await m.removeDownload(Number(id));
  started.length = 0;
  conn.type = 'cellular';
});

describe('downloads on cellular (Download on cellular off, the default)', () => {
  it('an automatic download waits for Wi-Fi, shown as such, and starts on the change to Wi-Fi', async () => {
    await m.download(ep(1));
    await tick();
    expect(m.downloadOf(1)?.state).toBe('queued');
    expect(m.waitingForWifi(m.downloadOf(1))).toBe(true);
    expect(statusCalls(1)).toBe(0);
    change('wifi');
    await tick();
    expect(statusCalls(1)).toBe(1);
    expect(m.waitingForWifi(m.downloadOf(1))).toBe(false);
  });

  it('a hand-tapped Download asks once; Download goes over cellular', async () => {
    const ask = vi.fn(async () => 'now' as const);
    await m.downloadByHand(ep(2), ask);
    await tick();
    expect(ask).toHaveBeenCalledTimes(1);
    expect(m.downloadOf(2)).toMatchObject({ manual: true, cellular: true });
    expect(statusCalls(2)).toBe(1);
  });

  it('Wait for Wi-Fi waits, then starts on Wi-Fi', async () => {
    await m.downloadByHand(ep(3), async () => 'wifi');
    await tick();
    expect(m.downloadOf(3)).toMatchObject({ manual: true, state: 'queued' });
    expect(m.downloadOf(3)?.cellular).toBeUndefined();
    expect(m.waitingForWifi(m.downloadOf(3))).toBe(true);
    expect(statusCalls(3)).toBe(0);
    change('wifi');
    await tick();
    expect(statusCalls(3)).toBe(1);
  });

  it('dismissing the question downloads nothing', async () => {
    await m.downloadByHand(ep(4), async () => null);
    expect(m.downloadOf(4)).toBeUndefined();
  });

  it('on Wi-Fi a hand-tapped Download does not ask', async () => {
    conn.type = 'wifi';
    const ask = vi.fn(async () => 'now' as const);
    await m.downloadByHand(ep(5), ask);
    expect(ask).not.toHaveBeenCalled();
    expect(m.downloadOf(5)?.manual).toBe(true);
  });

  it('a hand download that never answered Download (started on Wi-Fi) waits on cellular, as native', async () => {
    conn.type = 'cellular';
    await m.download(ep(8), { manual: true });
    await tick();
    expect(m.waitingForWifi(m.downloadOf(8))).toBe(true);
    expect(statusCalls(8)).toBe(0);
  });
});

describe('Download on cellular on', () => {
  it('downloads go over cellular and nothing asks; with the data saver too (native Low Data Mode)', async () => {
    const { setDownloadOnCellular } = await import('./cellular');
    setDownloadOnCellular(true);
    try {
      const ask = vi.fn(async () => 'now' as const);
      await m.downloadByHand(ep(6), ask);
      expect(ask).not.toHaveBeenCalled();
      await m.removeDownload(6);
      started.length = 0;
      conn.saveData = true;
      await m.download(ep(7));
      await tick();
      expect(statusCalls(7)).toBe(1);
      expect(m.waitingForWifi(m.downloadOf(7))).toBe(false);
    } finally { setDownloadOnCellular(false); conn.saveData = false; }
  });
});
