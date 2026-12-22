// SPDX-License-Identifier: AGPL-3.0-or-later
/* @refresh reload */
import { render } from '@solidjs/web';
import './app.css';
import { App } from './App';
import { start, me } from './state';
import { restore, flushOfflinePositions } from './player';
import { applySize } from './size';
import { navigate } from './router';
import { watchForUpdates } from './update';
import { initLocale } from './i18n';

applySize();

// The language first (en is inlined, so this does not wait on the network), then the first paint.
void initLocale().then(() => render(() => <App />, document.getElementById('app')!));
watchForUpdates();
start().then(() => { if (me()) { restore(); flushOfflinePositions(); } });
if ('serviceWorker' in navigator && import.meta.env.PROD) {
  navigator.serviceWorker.register('/sw.js', { scope: '/', updateViaCache: 'none' }).catch((e) => { (window as any).__swError = String(e?.message ?? e).slice(0, 200); });
}
navigator.storage?.persist?.().catch(() => {});
// A tapped notification asks the open app to show its episode.
navigator.serviceWorker?.addEventListener('message', (e) => { if (e.data?.type === 'open' && typeof e.data.url === 'string') navigate(e.data.url); });
