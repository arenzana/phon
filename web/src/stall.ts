// SPDX-License-Identifier: AGPL-3.0-or-later
// Guards for downloads that go quiet. Safari does not always reject a pending
// reader.read() when its fetch is aborted, and a Cache write can hang too, so
// an AbortController alone can leave a download frozen near its end. These
// race the operation against a timer and settle no matter what the browser does.

export class StallError extends Error {
  constructor(public what: string, public ms: number) { super(`stalled: no ${what} for ${Math.round(ms / 1000)} s`); }
}

/** Settles with p, or rejects with StallError after ms (and calls onStall). */
export function withTimeout<T>(p: Promise<T>, ms: number, what: string, onStall?: () => void): Promise<T> {
  let t: ReturnType<typeof setTimeout>;
  const timer = new Promise<never>((_, reject) => { t = setTimeout(() => { try { onStall?.(); } catch { /* best effort */ } reject(new StallError(what, ms)); }, ms); });
  return Promise.race([p, timer]).finally(() => clearTimeout(t));
}

/** Reads a stream to the end; no chunk for ms cancels the reader and rejects. */
export async function readAll(reader: ReadableStreamDefaultReader<Uint8Array>, ms: number, onChunk: (c: Uint8Array) => void, onStall?: () => void): Promise<void> {
  for (;;) {
    const { done, value } = await withTimeout(reader.read(), ms, 'data', () => {
      onStall?.();
      reader.cancel().catch(() => {}); // may never settle in Safari: not awaited
    });
    if (done) return;
    if (value) onChunk(value);
  }
}

/** Downloads whose progress has not moved for ms: the backstop for anything the guards above miss. */
export function stuck(active: { id: number; at: number }[], now: number, ms: number): number[] {
  return active.filter((a) => now - a.at >= ms).map((a) => a.id);
}
