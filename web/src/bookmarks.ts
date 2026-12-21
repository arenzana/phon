// SPDX-License-Identifier: AGPL-3.0-or-later
import { createSignal } from 'solid-js';
import { get, type Bookmark, type Episode } from './api';
import { send, discard } from './outbox';

// Bookmarks ("Bookmark this moment"), kept on the server and synced like
// positions (docs/api.md, Bookmarks). Adding works offline through the outbox;
// the client_id makes a replayed request land once.

export const [bookmarks, setBookmarks] = createSignal<Bookmark[]>([]);
const OLD = 'wilco.bookmarks'; // where they lived on the device before the server had them
const NEAR = 15; // seconds: tapping again within this of a bookmark removes it

const newId = () => (crypto.randomUUID?.() ?? Date.now().toString(36) + Math.random().toString(36).slice(2));

export async function loadBookmarks() {
  try {
    setBookmarks(await get<Bookmark[]>('/api/bookmarks'));
  } catch { return; /* offline: keep what we have */ }
  await moveOld();
}

/** Bookmarks made before the server kept them: send them up once. */
async function moveOld() {
  let old: Record<string, number[]> | null = null;
  try { old = JSON.parse(localStorage.getItem(OLD) ?? 'null'); } catch { /* unreadable: drop */ }
  if (!old) return;
  for (const [ep, times] of Object.entries(old)) {
    for (const t of times ?? []) {
      await send('POST', `/api/episodes/${ep}/bookmarks`, { position: t, client_id: `device-${ep}-${t}` }).catch(() => { /* episode gone */ });
    }
  }
  localStorage.removeItem(OLD);
  try { setBookmarks(await get<Bookmark[]>('/api/bookmarks')); } catch { /* next time */ }
}

export const bookmarksFor = (episodeId: number) => bookmarks().filter((b) => b.episode_id === episodeId).sort((a, b) => a.position - b.position);
export const nearBookmark = (episodeId: number, t: number) => bookmarksFor(episodeId).find((b) => Math.abs(b.position - t) < NEAR);

export async function addBookmark(ep: Episode, position: number) {
  const client_id = newId(), now = Date.now();
  const local: Bookmark = { id: -now, episode_id: ep.id, client_id, position, note: '', at: now, created_at: now, seq: 0, show_id: ep.show_id, episode_title: ep.title, show_title: ep.show_title };
  setBookmarks((list) => [local, ...list]);
  try {
    const b = await send<Bookmark>('POST', `/api/episodes/${ep.id}/bookmarks`, { position, at: now, client_id }, `bookmark:${client_id}`);
    if (b && !bookmarks().some((x) => x.client_id === client_id)) {
      // Removed while the request was on its way: remove the server's copy too.
      void send('DELETE', `/api/bookmarks/${b.id}`).catch(() => {});
    } else if (b) setBookmarks((list) => list.map((x) => (x.client_id === client_id ? b : x)));
  } catch {
    setBookmarks((list) => list.filter((x) => x.client_id !== client_id));
    throw new Error('not saved');
  }
}

export async function removeBookmark(b: Bookmark) {
  const before = bookmarks();
  setBookmarks(before.filter((x) => x !== b && (x.id !== b.id || b.id < 0)));
  if (b.id < 0) { if (b.client_id) await discard(`bookmark:${b.client_id}`); return; } // not on the server yet: drop the waiting POST
  try { await send('DELETE', `/api/bookmarks/${b.id}`); } catch (e: any) { if (e?.status !== 404) { setBookmarks(before); throw e; } }
}

/** Bookmark the moment, or remove the bookmark if there is one within 15 s. */
export function flipBookmark(ep: Episode, t: number): Promise<'added' | 'removed'> {
  const near = nearBookmark(ep.id, t);
  return near ? removeBookmark(near).then(() => 'removed' as const) : addBookmark(ep, Math.round(t * 10) / 10).then(() => 'added' as const);
}
