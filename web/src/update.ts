// SPDX-License-Identifier: AGPL-3.0-or-later
// A page left open (an installed PWA resumes from memory for days) keeps
// running the bundle it started with. Look for a newer build when the app
// comes back to the front and every half hour, and reload into it at a
// quiet moment: while hidden, or on coming back, and never while playing.
import { playing } from './player';

const mine = () => document.querySelector<HTMLScriptElement>('script[type="module"][src*="/assets/"]')?.getAttribute('src') ?? '';

/** The bundle a fresh load of index.html would run. */
export function bundleIn(html: string): string {
  return html.match(/<script[^>]+type="module"[^>]+src="([^"]*\/assets\/[^"]+)"/)?.[1]
    ?? html.match(/<script[^>]+src="([^"]*\/assets\/[^"]+)"[^>]*type="module"/)?.[1] ?? '';
}

let pending = false, last = 0;

async function check(): Promise<void> {
  const cur = mine();
  if (!cur || pending || Date.now() - last < 60_000) return;
  last = Date.now();
  try {
    const res = await fetch('/', { cache: 'no-store', credentials: 'same-origin' });
    if (!res.ok) return;
    const next = bundleIn(await res.text());
    if (next && next !== cur) pending = true;
    navigator.serviceWorker?.getRegistration().then((r) => r?.update()).catch(() => {});
  } catch { /* offline */ }
}

// A dialog that holds unsaved input or a choice blocks the reload. The full
// player is a dialog too, but it is a route (/player) that a reload restores,
// so it is marked data-reloadable and doesn't hold an update back.
/** No open dialog would lose anything to a reload. */
export const dialogsAllowReload = (doc: Document = document) => !doc.querySelector('[role="dialog"]:not([data-reloadable])');

function reloadIfQuiet() {
  if (pending && !playing() && dialogsAllowReload()) location.reload();
}

export function watchForUpdates() {
  if (!import.meta.env.PROD) return;
  document.addEventListener('visibilitychange', async () => {
    if (document.visibilityState === 'hidden') { reloadIfQuiet(); return; }
    await check();
    reloadIfQuiet();
  });
  window.setInterval(() => { void check().then(() => { if (document.visibilityState === 'hidden') reloadIfQuiet(); }); }, 30 * 60_000);
}
