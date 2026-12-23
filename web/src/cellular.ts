// SPDX-License-Identifier: AGPL-3.0-or-later
// Cellular data settings, as the native app has them: "Download on cellular"
// (off by default) and "Stream on cellular" (on by default). Per device.
//
// Only a browser that says what kind of connection it is on can honour them:
// Chrome on Android (and the PWA installed from it) has navigator.connection.type.
// Safari on iOS, Firefox and desktop browsers do not, so there the settings
// are hidden and nothing changes. The connection's speed estimate is never
// used to guess: fast 5G reads as "4g", slow hotel Wi-Fi as "3g".
// The browser's data saver (saveData) counts as cellular for downloads, as
// native treats Low Data Mode.
import { createSignal } from 'solid-js';

/** The part of NetworkInformation used here. */
export interface Connection {
  type?: string;
  saveData?: boolean;
  addEventListener?: (type: 'change', fn: () => void) => void;
}

export const DOWNLOAD_KEY = 'wilco.cellular.download';
export const STREAM_KEY = 'wilco.cellular.stream';

// The native app's strings, word for word (its String Catalog keys are the
// English text), for localization.
export const T = {
  group: 'Cellular data',
  downloadSetting: 'Download on cellular',
  downloadFooter: 'When off, downloads wait for Wi-Fi',
  streamSetting: 'Stream on cellular',
  streamFooter: 'When off, streaming needs Wi-Fi',
  waiting: 'Waiting for Wi-Fi',
  askTitle: 'Download now over cellular?',
  askMessage: 'Download on cellular is off in Settings. This episode can download now over cellular, or wait for Wi-Fi.',
  askDownload: 'Download',
  askWait: 'Wait for Wi-Fi',
  streamOff: 'Streaming over cellular is off',
  streamMessage: "This episode isn't downloaded, and Stream on cellular is off in Settings. Play anyway streams this episode over cellular.",
  playAnyway: 'Play anyway',
  settings: 'Settings',
  notNow: 'Not now',
};

// ---- the decisions (pure, for tests) ----

/** Whether this browser can tell cellular from Wi-Fi at all. */
export const canTell = (c: Connection | undefined) => typeof c?.type === 'string';
const isCellular = (c: Connection | undefined) => c?.type === 'cellular';
/** For downloads the data saver counts as cellular (native: Low Data Mode). */
const metered = (c: Connection | undefined) => isCellular(c) || (canTell(c) && !!c?.saveData);

/** Downloads wait for Wi-Fi: on cellular (or the data saver) with Download on cellular off.
 *  Automatic and hand-tapped alike, except one the user said "Download" to when asked (downloads.ts). */
export const downloadHeld = (c: Connection | undefined, downloadOnCellular: boolean) => metered(c) && !downloadOnCellular;

/** A Download tapped by hand asks first, in the same case. */
export const askBeforeManual = downloadHeld;

/** Streaming is held: on cellular, the setting off, the episode not downloaded, and not allowed by "Play anyway". */
export const streamHeld = (c: Connection | undefined, streamOnCellular: boolean, downloaded: boolean, allowed: boolean) =>
  isCellular(c) && !streamOnCellular && !downloaded && !allowed;

// ---- live state ----

export const connection = (): Connection | undefined => (globalThis.navigator as any)?.connection;

const read = (k: string, dflt: boolean) => { try { const v = localStorage.getItem(k); return v === null ? dflt : v === '1'; } catch { return dflt; } };
// The rules read these plain values (a Solid signal shows a write only after
// the update lands, and the queue re-checks right after a change); the
// signals are for the UI.
let dlOn = read(DOWNLOAD_KEY, false), stOn = read(STREAM_KEY, true);
const [dl, setDl] = createSignal(dlOn);
const [st, setSt] = createSignal(stOn);
export const downloadOnCellular = dl;
export const streamOnCellular = st;
export function setDownloadOnCellular(on: boolean) { try { localStorage.setItem(DOWNLOAD_KEY, on ? '1' : '0'); } catch { /* private mode */ } dlOn = on; setDl(on); fire(); }
export function setStreamOnCellular(on: boolean) { try { localStorage.setItem(STREAM_KEY, on ? '1' : '0'); } catch { /* private mode */ } stOn = on; setSt(on); }

/** Shown in Settings only where the browser reports its connection type. */
export const supported = () => canTell(connection());

// The connection as last seen, as a signal so the UI ("Waiting for Wi-Fi") follows it.
const [net, setNet] = createSignal<string>(connection()?.type ?? '');
export const connectionType = net;

const listeners = new Set<() => void>();
/** Runs fn when the connection changes (or a setting that decides what waits). */
export function onConnectionChange(fn: () => void) { listeners.add(fn); return () => listeners.delete(fn); }
function fire() { setNet(connection()?.type ?? ''); for (const fn of listeners) fn(); }
connection()?.addEventListener?.('change', fire);

// "Play anyway": allowed per episode until the app is reloaded.
const allowed = new Set<number>();
export const allowStream = (id: number) => { allowed.add(id); };

export const downloadWaits = () => downloadHeld(connection(), dlOn);
export const manualAsks = () => askBeforeManual(connection(), dlOn);
export const streamWaits = (id: number, downloaded: boolean) => streamHeld(connection(), stOn, downloaded, allowed.has(id));

/** For tests: forget "Play anyway" and re-read the settings. */
export function resetForTests() { allowed.clear(); dlOn = read(DOWNLOAD_KEY, false); stOn = read(STREAM_KEY, true); setDl(dlOn); setSt(stOn); fire(); }
