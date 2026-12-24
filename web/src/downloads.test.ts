// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { cleanupPlan, downloadCheck, playable, wantsAuto, type Download } from './downloads';

const original = { state: 'original' } as any, ready = { state: 'ready', rendition: { key: 'r1' } } as any;
const base: Download = { episode_id: 1, show_id: 1, url: '/api/episodes/1/audio?v=original', bytes: 10, state: 'done', at: 1, status: original };

describe('playable', () => {
  it('a finished download plays from its status', () => {
    expect(playable(base)).toBe(original);
  });
  it('while an upgrade is on its way, the copy it replaces still plays', () => {
    expect(playable({ ...base, state: 'downloading', status: ready, url: '/api/episodes/1/audio?v=r1', replaces: base.url, replaces_status: original })).toBe(original);
  });
  it('nothing stored yet: nothing to play offline', () => {
    expect(playable({ ...base, state: 'queued', status: undefined })).toBeNull();
    expect(playable(undefined)).toBeNull();
  });
});

describe('cleanupPlan (download clean-up, same rule as native)', () => {
  const H = 3600_000, now = 100 * H;
  const dl = (id: number, p: Partial<Download> = {}): Download => ({ episode_id: id, show_id: 1, url: `/a/${id}`, bytes: 10, state: 'done', at: 1, ...p });
  const none = () => false;
  const plan = (all: Download[], kept: number[] = [], loaded: (id: number) => boolean = none, at = now) => cleanupPlan(all, new Set(kept), loaded, at);

  it('1. removing from the Queue keeps the download and starts its 24 h', () => {
    expect(plan([dl(1)])).toEqual([{ id: 1, do: 'mark', at: now }]);
  });
  it('1. still kept 23 h later, removed at 24 h', () => {
    expect(plan([dl(1, { left_queue_at: now - 23 * H })])).toEqual([]);
    expect(plan([dl(1, { left_queue_at: now - 24 * H })])).toEqual([{ id: 1, do: 'remove' }]);
  });
  it('1. undo inside 24 h: back in the Queue clears the timer and keeps the file', () => {
    expect(plan([dl(1, { left_queue_at: now - 20 * H })], [1])).toEqual([{ id: 1, do: 'clear' }]);
    // and leaving again later starts a fresh 24 h rather than reusing the old time
    expect(plan([dl(1)], [], none, now + 30 * H)).toEqual([{ id: 1, do: 'mark', at: now + 30 * H }]);
  });
  it('1. an old download (finished long ago) removed from the Queue survives 24 h', () => {
    const old = dl(1, { at: now - 90 * 24 * H });
    expect(plan([old])).toEqual([{ id: 1, do: 'mark', at: now }]);
    expect(plan([{ ...old, left_queue_at: now }], [], none, now + 23.9 * H)).toEqual([]);
    expect(plan([{ ...old, left_queue_at: now }], [], none, now + 24 * H)).toEqual([{ id: 1, do: 'remove' }]);
  });
  it('2. downloads asked for by hand are never removed, played or not, in the Queue or not', () => {
    expect(plan([dl(1, { manual: true, left_queue_at: now - 99 * H }), dl(2, { manual: true, state: 'downloading' }), dl(3, { manual: true })])).toEqual([]);
  });
  it('3. a played episode (out of the Queue) is removed 24 h after, never one downloaded by hand', () => {
    expect(plan([dl(1, { left_queue_at: now - 25 * H }), dl(2, { manual: true, left_queue_at: now - 25 * H })])).toEqual([{ id: 1, do: 'remove' }]);
  });
  it('3. a played episode still in the Queue keeps its download (the Queue wins)', () => {
    expect(plan([dl(1)], [1])).toEqual([]);
  });
  it('3. played after it left the Queue: kept 24 h from when it was last in the player', () => {
    const d = dl(1, { left_queue_at: now - 20 * H });
    expect(plan([d], [], (id) => id === 1)).toEqual([{ id: 1, do: 'mark', at: now }]);
    expect(plan([{ ...d, left_queue_at: now }], [], none, now + 23 * H)).toEqual([]);
  });
  it('4. the episode in the player is never removed', () => {
    expect(plan([dl(1, { left_queue_at: now - 48 * H })], [], (id) => id === 1)).toEqual([{ id: 1, do: 'mark', at: now }]);
    expect(plan([dl(1, { left_queue_at: now - 30_000 })], [], (id) => id === 1, now)).toEqual([]); // no rewrite every sync
  });
  it('5. an unfinished automatic download outside the Queue is cancelled', () => {
    for (const state of ['queued', 'preparing', 'downloading', 'paused', 'failed'] as const)
      expect(plan([dl(1, { state })])).toEqual([{ id: 1, do: 'cancel' }]);
    expect(plan([dl(1, { state: 'downloading' })], [1])).toEqual([]);
  });
  it('records from before left_queue_at: played_at is read as the time it left, then replaced', () => {
    expect(plan([dl(1, { played_at: now - 2 * H })])).toEqual([{ id: 1, do: 'mark', at: now - 2 * H }]);
    expect(plan([dl(1, { played_at: now - 2 * H })], [1])).toEqual([{ id: 1, do: 'clear' }]);
  });
});

describe('wantsAuto (Remove download on a queued episode)', () => {
  it('the Queue fetches an episode with no download', () => expect(wantsAuto(undefined, false)).toBe(true));
  it('but not one whose download was removed by hand while it stays queued', () => expect(wantsAuto(undefined, true)).toBe(false));
  it('an existing record is handled by its state, not fetched again', () => {
    const d: Download = { episode_id: 1, show_id: 1, url: '', bytes: 0, state: 'queued', at: 0 };
    expect(wantsAuto(d, false)).toBe(false);
  });
});

describe('downloadCheck (a finished download against the server now)', () => {
  const r = (key: string, extra: any = {}) => ({ key, bytes: 1, content_type: 'audio/mp4', duration: 60, ...extra });
  const ready = (key: string, o: any = {}) => ({ state: 'ready', rendition: r(key), ...o }) as any;
  const orig = (o: any = {}) => ({ state: 'original', ...o }) as any;

  it('replaces an original once std1 is ready, and std1 once processing is off', () => {
    expect(downloadCheck(orig(), ready('std1'))).toBe('replace');
    expect(downloadCheck(orig(), orig())).toBe(null); // std1 not ready yet: keep the original
    expect(downloadCheck(ready('std1'), orig({ processing: 'off' }))).toBe('replace');
    expect(downloadCheck(ready('std1'), ready('std1'))).toBe(null);
  });

  it('replaces a trimmed download made by an older version', () => {
    const legacy = { state: 'ready', rendition: r('aac96-trim', { timeline: [{ start: 0, end: 10 }] }) } as any;
    expect(downloadCheck(legacy, ready('std1'))).toBe('replace');
    expect(downloadCheck(legacy, orig({ processing: 'off' }))).toBe('replace');
  });

  it('only refreshes the stored status when the silence map arrives or changes', () => {
    expect(downloadCheck(ready('std1'), ready('std1', { silences: [[1, 2]], silences_v: 1 }))).toBe('status');
    expect(downloadCheck(ready('std1', { silences: [[1, 2]], silences_v: 1 }), ready('std1', { silences: [[1, 2]], silences_v: 1 }))).toBe(null);
    expect(downloadCheck(ready('std1', { silences: [[1, 2]], silences_v: 1 }), ready('std1', { silences: [[1.1, 1.9]], silences_v: 2 }))).toBe('status'); // a gentler map replaces the stored one
    expect(downloadCheck(undefined, ready('std1'))).toBe(null);
    expect(downloadCheck(ready('std1'), null)).toBe(null);
  });
});
