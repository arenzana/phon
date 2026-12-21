// SPDX-License-Identifier: AGPL-3.0-or-later
// A small promise wrapper over IndexedDB, shared with the service worker's
// copy in public/sw.js (same database name, version and stores: keep in step).
//   kv:        cached lists and settings, by key
//   outbox:    actions taken offline, in order (auto-increment id)
//   downloads: one record per downloaded episode, by episode id
export const DB_NAME = 'wilco';
export const DB_VERSION = 1;

let opening: Promise<IDBDatabase> | null = null;

export function db(): Promise<IDBDatabase> {
  if (opening) return opening;
  opening = new Promise((resolve, reject) => {
    if (typeof indexedDB === 'undefined') return reject(new Error('no IndexedDB'));
    const req = indexedDB.open(DB_NAME, DB_VERSION);
    req.onupgradeneeded = () => {
      const d = req.result;
      if (!d.objectStoreNames.contains('kv')) d.createObjectStore('kv');
      if (!d.objectStoreNames.contains('outbox')) d.createObjectStore('outbox', { keyPath: 'id', autoIncrement: true });
      if (!d.objectStoreNames.contains('downloads')) d.createObjectStore('downloads', { keyPath: 'episode_id' });
    };
    req.onsuccess = () => {
      const d = req.result;
      d.onversionchange = () => { d.close(); opening = null; };
      resolve(d);
    };
    req.onerror = () => { opening = null; reject(req.error); };
    req.onblocked = () => { opening = null; reject(new Error('IndexedDB blocked')); };
  });
  return opening;
}

function done<T>(req: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => { req.onsuccess = () => resolve(req.result); req.onerror = () => reject(req.error); });
}

export async function idbGet<T>(store: string, key: IDBValidKey): Promise<T | undefined> {
  const d = await db();
  return done(d.transaction(store).objectStore(store).get(key));
}
export async function idbAll<T>(store: string): Promise<T[]> {
  const d = await db();
  return done(d.transaction(store).objectStore(store).getAll());
}
export async function idbPut(store: string, value: unknown, key?: IDBValidKey): Promise<IDBValidKey> {
  const d = await db();
  return done(d.transaction(store, 'readwrite').objectStore(store).put(value, key));
}
export async function idbDelete(store: string, key: IDBValidKey): Promise<void> {
  const d = await db();
  await done(d.transaction(store, 'readwrite').objectStore(store).delete(key));
}
export async function idbClear(store: string): Promise<void> {
  const d = await db();
  await done(d.transaction(store, 'readwrite').objectStore(store).clear());
}
