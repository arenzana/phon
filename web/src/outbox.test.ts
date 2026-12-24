// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it, vi } from 'vitest';

const store = new Map<number, any>();
const sentBodies: any[] = [];
let nextId = 1;
vi.mock('./idb', () => ({
  idbAll: vi.fn(async () => [...store.values()].map((v) => ({ ...v }))),
  idbDelete: vi.fn(async (_s: string, id: number) => void store.delete(id)),
  idbPut: vi.fn(async (_s: string, v: any) => { const id = v.id ?? nextId++; store.set(id, { ...v, id }); }),
}));
vi.mock('./debuglog', () => ({ debug: vi.fn() }));
vi.mock('./api', () => {
  class ApiError extends Error { constructor(public status: number, m: string) { super(m); } }
  return {
    ApiError,
    api: vi.fn(async (_m: string, path: string, body?: any) => {
      if (path === '/poison') throw new ApiError(500, 'boom');
      if (path === '/offline') throw new ApiError(0, 'offline');
      sentBodies.push(body);
      return {};
    }),
  };
});

describe('outbox', () => {
  it('stamps when a held-back change was made, and only then', async () => {
    const { send } = await import('./outbox');
    sentBodies.length = 0;
    await send('PUT', '/now', { state: 'played' }, undefined, { stamp: true });
    expect(sentBodies[0]).toEqual({ state: 'played' }); // sent at once: the server's clock decides
    const before = Date.now();
    await send('PUT', '/offline', { state: 'played' }, 'k', { stamp: true });
    const held = [...store.values()].find((p) => p.path === '/offline');
    expect(held.body.state).toBe('played');
    expect(held.body.at).toBeGreaterThanOrEqual(before);
    expect(held.body.at).toBe(held.at);
    store.clear();
  });

  it('gives up on a request the server keeps failing, so later ones go through', async () => {
    const { flush, pendingCount, flushOffline, MAX_TRIES } = await import('./outbox');
    store.set(nextId, { id: nextId++, method: 'PUT', path: '/poison', at: Date.now() });
    store.set(nextId, { id: nextId++, method: 'PUT', path: '/fine', at: Date.now() });
    await flush();
    expect(pendingCount()).toBe(2);
    expect(flushOffline()).toBe(false); // server trouble, not offline: refresh may go on
    for (let i = 1; i < MAX_TRIES; i++) await flush();
    expect(pendingCount()).toBe(0);
    expect(store.size).toBe(0);
  });

  it('drops a failing request older than a day at once', async () => {
    const { flush, pendingCount } = await import('./outbox');
    store.set(nextId, { id: nextId++, method: 'PUT', path: '/poison', at: Date.now() - 25 * 3600_000 });
    await flush();
    expect(pendingCount()).toBe(0);
  });
});
