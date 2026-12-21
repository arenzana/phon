// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment node
import { describe, expect, it, vi, afterEach } from 'vitest';
import { StallError, readAll, stuck, withTimeout } from './stall';

afterEach(() => vi.useRealTimers());

/** A reader that hands out chunks, then hangs forever: what Safari did with episode 6968. */
function hangingReader(chunks: number) {
  let n = 0, cancelled = false;
  const reader = {
    read: () => (n < chunks ? Promise.resolve({ done: false, value: new Uint8Array(10) }).finally(() => n++) : new Promise(() => {})),
    cancel: () => { cancelled = true; return new Promise(() => {}); }, // never settles either
  } as unknown as ReadableStreamDefaultReader<Uint8Array>;
  return { reader, wasCancelled: () => cancelled };
}

describe('readAll', () => {
  it('rejects with StallError when the last chunk never comes, even if abort and cancel do nothing', async () => {
    vi.useFakeTimers();
    const { reader, wasCancelled } = hangingReader(9);
    let got = 0, stalled = false;
    const p = readAll(reader, 30_000, (c) => (got += c.length), () => (stalled = true));
    const out = p.catch((e) => e);
    await vi.advanceTimersByTimeAsync(29_000);
    expect(stalled).toBe(false);
    await vi.advanceTimersByTimeAsync(1_500);
    const e = await out;
    expect(e).toBeInstanceOf(StallError);
    expect(got).toBe(90);
    expect(stalled).toBe(true);
    expect(wasCancelled()).toBe(true);
  });

  it('reads to the end when data keeps coming', async () => {
    const body = new Response(new Uint8Array(1000)).body!;
    let got = 0;
    await readAll(body.getReader(), 1000, (c) => (got += c.length));
    expect(got).toBe(1000);
  });
});

describe('withTimeout', () => {
  it('covers a Cache write that never finishes', async () => {
    vi.useFakeTimers();
    const out = withTimeout(new Promise(() => {}), 30_000, 'cache write').catch((e) => e);
    await vi.advanceTimersByTimeAsync(30_001);
    expect(String(await out)).toContain('cache write');
  });
  it('passes results and errors through', async () => {
    expect(await withTimeout(Promise.resolve(7), 10, 'x')).toBe(7);
    await expect(withTimeout(Promise.reject(new Error('boom')), 10, 'x')).rejects.toThrow('boom');
  });
});

describe('stuck', () => {
  it('names downloads with no progress for the window', () => {
    expect(stuck([{ id: 1, at: 0 }, { id: 2, at: 50_000 }], 60_000, 30_000)).toEqual([1]);
  });
});
