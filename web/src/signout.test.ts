// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it, vi } from 'vitest';

const cleared: string[] = [];
vi.mock('./idb', () => ({ idbClear: vi.fn(async (s: string) => void cleared.push(s)) }));
vi.mock('./downloads', () => ({ forgetDownloads: vi.fn() }));
const disable = vi.fn(async () => {});
vi.mock('./platform', () => ({ platform: { notifications: { disable } } }));
const mem = new Map<string, string>();
vi.stubGlobal('localStorage', { getItem: (k: string) => mem.get(k) ?? null, setItem: (k: string, v: string) => void mem.set(k, String(v)), removeItem: (k: string) => void mem.delete(k), key: (i: number) => [...mem.keys()][i] ?? null, get length() { return mem.size; } });
const deleted: string[] = [];
vi.stubGlobal('caches', {
  keys: async () => ['wilco-shell-v1', 'wilco-audio-v1', 'wilco-data-v1', 'wilco-art-v1', 'other'],
  delete: async (n: string) => { deleted.push(n); return true; },
});

describe('wipeLocal', () => {
  it('leaves nothing of the last person: keys, stores, caches, notifications', async () => {
    const { wipeLocal } = await import('./signout');
    for (const k of ['wilco.current', 'wilco.pos.12', 'wilco.pos.13', 'wilco.search.recent', 'wilco.device', 'wilco.size']) localStorage.setItem(k, '1');
    await wipeLocal();
    expect(disable).toHaveBeenCalled();
    expect([...mem.keys()].sort()).toEqual(['wilco.device', 'wilco.size']);
    expect(cleared.sort()).toEqual(['downloads', 'kv', 'outbox']);
    expect(deleted.sort()).toEqual(['wilco-art-v1', 'wilco-audio-v1', 'wilco-data-v1']);
  });
});
