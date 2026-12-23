// SPDX-License-Identifier: AGPL-3.0-or-later
// Cellular data settings, as the native app has them: "Download on cellular"
// (off by default) and "Stream on cellular" (on by default). Per device.
//
// Only a browser that says what kind of connection it is on can honour them:
// Chrome on Android (and the PWA installed from it) has navigator.connection.type.
// Safari on iOS, Firefox and desktop browsers do not, so there the settings
// are hidden and nothing changes. The connection's speed estimate is never
// used to guess: fast 5G reads as "4g", slow hotel Wi-Fi as "3g".
// saveData (the browser's data saver) also holds automatic downloads.
import { createSignal } from 'solid-js';

/** The part of NetworkInformation used here. */
export interface Connection {
  type?: string;
  saveData?: boolean;
  addEventListener?: (type: 'change', fn: () => void) => void;
}

export const DOWNLOAD_KEY = 'wilco.cellular.download';
export const STREAM_KEY = 'wilco.cellular.stream';

// Strings shared with the native app (String Catalog keys in comments), for localization.
export const T = {
  downloadSetting: 'Download on cellular',          // settings.cellular.download
  downloadFooter: 'When off, automatic downloads wait for Wi-Fi.', // settings.cellular.download.footer
  streamSetting: 'Stream on cellular',              // settings.cellular.stream
  streamFooter: 'When off, only downloaded episodes play over cellular.', // settings.cellular.stream.footer
  waiting: 'Waiting for Wi-Fi',                     // downloads.waitingForWifi
  askTitle: 'Download now over cellular?',          // downloads.cellular.ask.title
  askDownload: 'Download',                          // downloads.cellular.ask.download
  askWait: 'Wait for Wi-Fi',                        // downloads.cellular.ask.wait
  streamOff: 'Streaming is off on cellular',        // player.cellular.streamOff
  playAnyway: 'Play anyway',                        // player.cellular.playAnyway
};

// ---- the decisions (pure, for tests) ----

/** Whether this browser can tell cellular from Wi-Fi at all. */
export const canTell = (c: Connection | undefined) => typeof c?.type === 'string';
const isCellular = (c: Connection | undefined) => c?.type === 'cellular';

/** An automatic (Queue) download waits: on cellular with the setting off, or with the data saver on. */
export const autoHeld = (c: Connection | undefined, downloadOnCellular: boolean) =>
  isCellular(c) && (!downloadOnCellular || !!c?.saveData);

/** A Download tapped by hand asks first: on cellular with the setting off. */
export const askBeforeManual = (c: Connection | undefined, downloadOnCellular: boolean) =>
  isCellular(c) && !downloadOnCellular;

/** A download told to "Wait for Wi-Fi" waits while on cellular, whatever the setting. */
export const wifiHeld = (c: Connection | undefined) => isCellular(c);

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

export const autoWaits = () => autoHeld(connection(), dlOn);
export const manualAsks = () => askBeforeManual(connection(), dlOn);
export const wifiWaits = () => wifiHeld(connection());
export const streamWaits = (id: number, downloaded: boolean) => streamHeld(connection(), stOn, downloaded, allowed.has(id));

/** For tests: forget "Play anyway" and re-read the settings. */
export function resetForTests() { allowed.clear(); dlOn = read(DOWNLOAD_KEY, false); stOn = read(STREAM_KEY, true); setDl(dlOn); setSt(stOn); fire(); }
