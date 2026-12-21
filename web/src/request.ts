// SPDX-License-Identifier: AGPL-3.0-or-later
import { createEffect, createMemo, createSignal } from 'solid-js';

// A request whose answer the screen shows when it lands: what Solid 1's
// createResource did, kept for the screens written around it. The value is
// undefined until the first answer and keeps the last answer while a new one
// loads (no <Loading> boundary holds the screen); only the newest request's
// answer is kept. A falsy source (null, undefined, false) asks nothing.

export type RequestState = 'unresolved' | 'pending' | 'ready' | 'refreshing' | 'errored';

export interface Request<T> {
  (): T | undefined;
  readonly state: RequestState;
  readonly loading: boolean;
  readonly error: unknown;
  /** The last answer (the same as calling it). */
  readonly latest: T | undefined;
}

export interface RequestActions<T> {
  /** Asks again with the same source; the last answer stays meanwhile. */
  refetch: () => void;
  /** Replaces the answer locally (a value, or a function of the last one). */
  mutate: (v: T | undefined | ((last: T | undefined) => T | undefined)) => void;
}

export function createRequest<T>(fetcher: () => Promise<T>): [Request<T>, RequestActions<T>];
export function createRequest<T, S>(source: () => S | false | null | undefined, fetcher: (s: S) => Promise<T>): [Request<T>, RequestActions<T>];
export function createRequest<T, S>(a: any, b?: any): [Request<T>, RequestActions<T>] {
  // A memo, so an unchanged source (the same id) does not ask again.
  const source: () => S | false | null | undefined = b ? createMemo(a as () => S | false | null | undefined) : () => true as S;
  const fetcher: (s: S) => Promise<T> = b ?? a;
  const [value, setValue] = createSignal<T | undefined>(undefined);
  const [state, setState] = createSignal<RequestState>('unresolved');
  const [error, setError] = createSignal<unknown>(undefined);
  let answered = false, asked = 0, last: S | false | null | undefined;

  const ask = (s: S | false | null | undefined) => {
    const n = ++asked;
    if (s == null || s === false) { setError(undefined); setState(answered ? 'ready' : 'unresolved'); return; }
    setState(answered ? 'refreshing' : 'pending');
    let p: Promise<T>;
    try { p = Promise.resolve(fetcher(s)); } catch (e) { p = Promise.reject(e); }
    p.then(
      (v) => { if (n !== asked) return; answered = true; setValue(() => v); setError(undefined); setState('ready'); },
      (e) => { if (n !== asked) return; answered = true; setError(() => e); setState('errored'); },
    );
  };
  createEffect(source, (s) => { last = s; ask(s); });

  const read = (() => (state() === 'errored' ? undefined : value())) as Request<T>;
  Object.defineProperties(read, {
    state: { get: state },
    loading: { get: () => state() === 'pending' || state() === 'refreshing' },
    error: { get: error },
    latest: { get: read },
  });
  const mutate: RequestActions<T>['mutate'] = (v) => setValue(typeof v === 'function' ? (v as (last: T | undefined) => T | undefined) : () => v);
  return [read, { refetch: () => ask(last), mutate }];
}
