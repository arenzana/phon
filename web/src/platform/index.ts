// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Episode } from '../api';
import { webPlatform } from './web';

// Downloads and notifications go through this interface, so a native iOS
// shell can provide its own (background URLSession downloads, APNs) if the
// debug logs from real devices show the web versions are not enough. Today
// there is one implementation: the browser's (service worker, Cache API,
// Background Fetch where available, Web Push).

export type DownloadState = 'queued' | 'preparing' | 'downloading' | 'paused' | 'failed' | 'done';
export interface DownloadInfo {
  state: DownloadState;
  bytes: number;
  received?: number;
  speed?: number;        // bytes per second while downloading
  stalled?: boolean;     // no progress for 30 s; retrying
  error?: string;        // when failed
  title?: string;
  show_title?: string;
  show_id?: number;
}

export interface Downloads {
  /** true when downloads continue with the app closed (Background Fetch, native). */
  readonly background: boolean;
  /** Adds an episode to the download queue (by hand: kept after it leaves the Queue). */
  start(ep: Episode): Promise<void>;
  pause(episodeId: number): Promise<void>;
  /** Resumes a paused download or retries a failed one. */
  resume(episodeId: number): Promise<void>;
  /** Stops and deletes a download, finished or not. */
  remove(episodeId: number): Promise<void>;
  /** Reactive: what is downloaded or on its way. */
  list(): Record<number, DownloadInfo>;
  isDownloaded(episodeId: number): boolean;
  /** Reactive: queued but waiting for Wi-Fi (cellular settings, cellular.ts). */
  waitingForWifi(episodeId: number): boolean;
  /** Keep every queued episode downloaded (when on, up to limit bytes; 0 = none); forget played episodes after a day. */
  sync(queue: Episode[], played: Set<number>, prefs: { on: boolean; limit: number }): Promise<void>;
  /** Bytes used by downloads. */
  used(): Promise<number>;
}

export type Permission = 'granted' | 'denied' | 'default' | 'unsupported';

export interface Notifications {
  /** Why not, when unsupported: e.g. iOS outside the home screen. */
  supported(): Promise<{ ok: boolean; reason?: 'no-push' | 'not-installed' | 'not-configured' }>;
  permission(): Permission;
  /** Must be called from a tap. Resolves true when this device will get notifications. */
  enable(): Promise<boolean>;
  disable(): Promise<void>;
  enabled(): Promise<boolean>;
  /** Sends a test notification to this user's devices; returns how many got it. */
  test(): Promise<number>;
  /** The Inbox count on the app icon. */
  badge(count: number): void;
}

export interface Platform {
  readonly name: string;
  readonly downloads: Downloads;
  readonly notifications: Notifications;
}

// A native shell injects window.PhonNative (formerly WilcoNative) before the app loads.
export const platform: Platform = (globalThis as any).PhonNative ?? (globalThis as any).WilcoNative ?? webPlatform;
