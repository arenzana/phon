// @vitest-environment happy-dom
import { describe, it, expect } from 'vitest';
import { flush } from 'solid-js';
import { items } from './EpisodeMenu';
import { setInbox, setQueue } from '../state';
import type { Episode } from '../api';

const ep = (id: number, p: Partial<Episode> = {}) => ({ id, show_id: 7, show_title: 'S', title: 'T' + id, has_audio: true, state: 'queued', ...p }) as Episode;
// Signal writes land at the next update.
const labels = (e: Episode) => (flush(), items(e)).map((g) => g.map((i) => i.label));

describe('episode menu (as native EpisodeMenuItems)', () => {
  it('a queued episode', () => {
    setQueue([ep(1)]); setInbox([]);
    expect(labels(ep(1))).toEqual([['Play'], ['Remove from Queue', 'Mark as played'], ['Download'], ['Episode info', 'Go to show'], ['Share episode…']]);
  });
  it('with a position, Share from there', () => {
    setQueue([ep(4, { position: 377 })]); setInbox([]);
    expect(labels(ep(4, { position: 377 })).at(-1)).toEqual(['Share episode…', 'Share from 6:17']);
  });
  it('an Inbox episode', () => {
    setQueue([]); setInbox([ep(2, { state: 'inbox' })]);
    expect(labels(ep(2, { state: 'inbox' }))[1]).toEqual(['Add to Queue', 'Hold', 'Dismiss', 'Mark as played']);
  });
  it('a played episode without audio', () => {
    setQueue([]); setInbox([]);
    expect(labels(ep(3, { state: 'played', has_audio: false }))).toEqual([['Episode info', 'Go to show'], ['Share episode…']]);
  });
});
