// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it, vi, beforeEach } from 'vitest';

const calls: { method: string; path: string; body: any }[] = [];
vi.mock('./outbox', () => ({
  send: vi.fn(async (method: string, path: string, body: any) => {
    calls.push({ method, path, body });
    if (method === 'POST') return { id: 7, episode_id: 42, client_id: body.client_id, position: body.position, note: '', at: body.at, created_at: 1, seq: 1, show_id: 3, episode_title: 'Ep', show_title: 'Show' };
    return undefined;
  }),
  discard: vi.fn(async (key: string) => { calls.push({ method: 'DISCARD', path: key, body: null }); return true; }),
}));
vi.mock('./api', () => ({ get: vi.fn(async () => []) }));

import { bookmarks, flipBookmark, nearBookmark, setBookmarks, removeBookmark } from './bookmarks';

const ep = { id: 42, show_id: 3, title: 'Ep', show_title: 'Show' } as any;

describe('bookmarks', () => {
  beforeEach(() => { calls.length = 0; setBookmarks([]); });

  it('adds at the moment, then a second tap nearby removes it', async () => {
    expect(await flipBookmark(ep, 1420.46)).toBe('added');
    expect(calls[0]).toMatchObject({ method: 'POST', path: '/api/episodes/42/bookmarks', body: { position: 1420.5 } });
    expect(calls[0].body.client_id).toBeTruthy();
    expect(bookmarks()).toHaveLength(1);
    expect(bookmarks()[0].id).toBe(7); // the server's copy replaced the optimistic one
    expect(nearBookmark(42, 1430)).toBeDefined();
    expect(await flipBookmark(ep, 1430)).toBe('removed');
    expect(calls[1]).toMatchObject({ method: 'DELETE', path: '/api/bookmarks/7' });
    expect(bookmarks()).toHaveLength(0);
  });

  it('a tap more than 15 s away is a new bookmark', async () => {
    await flipBookmark(ep, 100);
    expect(await flipBookmark(ep, 120)).toBe('added');
    expect(calls.map((c) => c.method)).toEqual(['POST', 'POST']);
  });

  it('removing a bookmark made offline drops its waiting POST', async () => {
    const b = { id: -5, episode_id: 42, client_id: 'abc', position: 10, note: '', at: 5, created_at: 5, seq: 0, show_id: 3, episode_title: 'Ep', show_title: 'Show' };
    setBookmarks([b]);
    await removeBookmark(b);
    expect(calls).toEqual([{ method: 'DISCARD', path: 'bookmark:abc', body: null }]);
    expect(bookmarks()).toHaveLength(0);
  });
});
