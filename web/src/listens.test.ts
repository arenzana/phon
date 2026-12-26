// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest';

let reply: () => Promise<any> = async () => ({ history: true });
const posted: any[][] = [];
vi.mock('./api', () => {
  class ApiError extends Error { constructor(public status: number, m: string) { super(m); } }
  return { ApiError, api: vi.fn(async (_m: string, _p: string, body: any) => { posted.push(body); return reply(); }) };
});

import { ApiError } from './api';
import { configureListens, openSpan, tickSpan, closeSpan, queued, sendListens, recoverOpenSpan, dropListens, finish, overlap, spanOpen } from './listens';

const T0 = Date.UTC(2026, 11, 26, 10, 0, 0);

beforeEach(() => {
  localStorage.clear();
  dropListens();
  posted.length = 0;
  reply = async () => ({ history: true });
  configureListens({ enabled: () => true, context: () => ({ skips: [], silences: [] }) });
});

describe('listening spans', () => {
  it('counts heard seconds at the span speed, capped by wall time', () => {
    openSpan(7, 100, 1.5, T0);
    tickSpan(160, T0 + 40_000);
    closeSpan(160, T0 + 40_000);
    const [sp] = queued();
    expect(sp).toMatchObject({ episode_id: 7, from_s: 100, to_s: 160, listened_s: 40, speed: 1.5, client: 'web', finished: false });
    expect(sp.ended_at - sp.started_at).toBe(40_000);
    expect(typeof sp.tz_offset_min).toBe('number');
  });

  it('drops spans under 5 seconds', () => {
    openSpan(7, 0, 1, T0);
    closeSpan(4, T0 + 4000);
    expect(queued()).toEqual([]);
  });

  it('counts skipped chapters and silences inside the range; overlaps count as skips', () => {
    const sp = finish({ id: 'x', episode_id: 1, started_at: T0, last_at: 0, from_s: 0, to_s: 200, speed: 2 }, T0 + 200_000, true,
      { skips: [[50, 100], [500, 600]], silences: [[10, 12], [90, 110], [150, 151]] })!;
    // skips 50 s; silences 2 + 10 (100–110, the part outside the chapter) + 1
    expect(sp.saved_skips_s).toBe(50);
    expect(sp.saved_silence_s).toBe(13);
    expect(sp.skipped_chapters).toBe(1);
    expect(sp.listened_s).toBe((200 - 50 - 13) / 2);
    expect(sp.finished).toBe(true);
  });

  it('merges overlapping spans when measuring', () => {
    expect(overlap(0, 100, [[10, 30], [20, 40], [90, 120]])).toBe(40);
  });

  it('cuts a span after 600 s and opens the next at the same position', () => {
    openSpan(7, 0, 1, T0);
    tickSpan(300, T0 + 300_000);
    tickSpan(600, T0 + 600_000);
    expect(queued()).toHaveLength(1);
    expect(spanOpen()).toBe(true);
    closeSpan(620, T0 + 620_000);
    const q = queued();
    expect(q).toHaveLength(2);
    expect(q[1].from_s).toBe(600);
    expect(q[1].listened_s).toBe(20);
  });

  it('a speed or episode change closes the open span', () => {
    openSpan(7, 0, 1, T0);
    tickSpan(30, T0 + 30_000);
    openSpan(7, 30, 1, T0 + 30_000); // same episode and speed: still open
    expect(queued()).toHaveLength(0);
    openSpan(8, 0, 1, T0 + 30_000);
    expect(queued()).toHaveLength(1);
  });

  it('records nothing while Listening history is off', () => {
    configureListens({ enabled: () => false });
    openSpan(7, 0, 1, T0);
    closeSpan(60, T0 + 60_000);
    expect(queued()).toEqual([]);
  });

  it('recovers a span left open by a crash', () => {
    openSpan(7, 0, 1, T0);
    tickSpan(30, T0 + 30_000); // saved: first save is forced at open, this one is 30 s later
    const saved = localStorage.getItem('phon.listens.open');
    dropListens();
    localStorage.setItem('phon.listens.open', saved!);
    recoverOpenSpan();
    expect(queued()).toHaveLength(1);
    expect(queued()[0].listened_s).toBe(30);
    expect(localStorage.getItem('phon.listens.open')).toBeNull();
  });
});

describe('sending', () => {
  const fill = (n: number) => { for (let i = 0; i < n; i++) { openSpan(1, i * 100, 1, T0 + i * 100_000); closeSpan(i * 100 + 60, T0 + i * 100_000 + 60_000); } };

  it('sends in batches and empties the queue on 200', async () => {
    fill(3);
    await sendListens();
    expect(posted).toHaveLength(1);
    expect(posted[0]).toHaveLength(3);
    expect(queued()).toEqual([]);
  });

  it('keeps the batch when offline or on 5xx, drops it on 400', async () => {
    fill(2);
    reply = async () => { throw new ApiError(0, 'offline'); };
    await sendListens();
    expect(queued()).toHaveLength(2);
    reply = async () => { throw new ApiError(503, 'busy'); };
    await sendListens();
    expect(queued()).toHaveLength(2);
    reply = async () => { throw new ApiError(400, 'bad'); };
    await sendListens();
    expect(queued()).toEqual([]);
  });

  it('drops everything when the server says history is off', async () => {
    fill(2);
    reply = async () => ({ stored: 0, history: false });
    await sendListens();
    expect(queued()).toEqual([]);
  });
});
