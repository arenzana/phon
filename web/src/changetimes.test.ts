// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it, vi, beforeEach } from 'vitest';

// A change held back offline carries the time it was made, so the server can
// tell it from a newer one made elsewhere; one sent at once carries none.
const calls: { method: string; path: string; body: any; opts?: any }[] = [];
vi.mock('./outbox', () => ({
  send: vi.fn(async (method: string, path: string, body: any, _key?: string, opts?: any) => { calls.push({ method, path, body, opts }); return undefined; }),
  flush: vi.fn(async () => {}),
  discard: vi.fn(async () => false),
}));
vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  post: vi.fn(async (path: string, body: any) => { calls.push({ method: 'POST', path, body }); return []; }),
}));

import { moveAfter, setQueue, setState } from './state';

const ep = (id: number) => ({ id, show_id: 1, title: `E${id}`, state: 'queued', published_at: id }) as any;

describe('change times', () => {
  beforeEach(() => { calls.length = 0; setQueue([ep(1), ep(2), ep(3)]); });

  it('a state change asks the outbox to stamp its time if held back', async () => {
    await setState(ep(2), 'played');
    const c = calls.find((x) => x.path === '/api/episodes/2/state')!;
    expect(c.body).toEqual({ state: 'played', snooze_until: 0 });
    expect(c.opts).toEqual({ stamp: true });
  });

  it('a queue move names both neighbours, and no time (sent at once)', async () => {
    await moveAfter(3, 1); // 1, 3, 2
    const c = calls.find((x) => x.path === '/api/queue/move')!;
    expect(c.body).toMatchObject({ episode_id: 3, after: 1, before: 2 });
    expect(c.body.at).toBeUndefined();
  });

  it('a move to the end names no next neighbour', async () => {
    await moveAfter(1, 3);
    expect(calls[0].body).toMatchObject({ episode_id: 1, after: 3, before: 0 });
  });
});
