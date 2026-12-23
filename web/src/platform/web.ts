// SPDX-License-Identifier: AGPL-3.0-or-later
import { t } from '../i18n';
import { get, post, api } from '../api';
import { closeIfLoaded } from '../player';
import { ask } from '../ui/Ask';
import { downloads, downloadOf, isDownloaded, download, downloadByHand, waitingForWifi, removeByUser, autoDownload, downloadedBytes, persist, loadDownloads, pause, resume } from '../downloads';
import { debug } from '../debuglog';
import type { Platform, Permission } from './index';

const b64ToBytes = (s: string) => {
  const raw = atob(s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4));
  return Uint8Array.from(raw, (c) => c.charCodeAt(0));
};
const standalone = () => matchMedia('(display-mode: standalone)').matches || (navigator as any).standalone === true;
const isIOS = () => /iPad|iPhone|iPod/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
const deviceName = () => {
  const ua = navigator.userAgent;
  const os = /iPhone/.test(ua) ? 'iPhone' : /iPad|Macintosh.*Mobile/.test(ua) || isIOS() && /Macintosh/.test(ua) ? 'iPad' : /Android/.test(ua) ? 'Android' : /Mac/.test(ua) ? 'Mac' : /Windows/.test(ua) ? 'Windows' : 'Linux';
  const br = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : 'Safari';
  return `${os} · ${br}`;
};

async function registration() {
  if (!('serviceWorker' in navigator)) return null;
  return navigator.serviceWorker.ready.catch(() => null);
}

export const webPlatform: Platform = {
  name: 'web',
  downloads: {
    background: false, // Background Fetch is off (downloads.ts)
    start: async (ep) => {
      await persist();
      return downloadByHand(ep, () => ask({ title: t('cellular.askTitle'), message: t('cellular.askMessage'), primary: { label: t('cellular.askDownload'), value: 'now' as const }, secondary: { label: t('cellular.askWait'), value: 'wifi' as const } }));
    },
    pause,
    resume,
    // "Remove download" on the episode in the player stops and closes it
    // first (every place the action exists goes through here). Cancelling a
    // download still on its way does not: playback never used it.
    remove: async (id) => {
      if (downloadOf(id)?.state === 'done') closeIfLoaded(id);
      await removeByUser(id);
    },
    list: downloads,
    isDownloaded,
    waitingForWifi: (id) => waitingForWifi(downloadOf(id)),
    sync: async (queue, played, prefs) => { await loadDownloads(); if (prefs.on) await persist(); return autoDownload(queue, played, prefs.on, prefs.limit); },
    used: downloadedBytes,
  },
  notifications: {
    async supported() {
      if (!('PushManager' in window) || !('serviceWorker' in navigator) || typeof Notification === 'undefined') {
        return { ok: false, reason: isIOS() && !standalone() ? 'not-installed' : 'no-push' };
      }
      const info = await get<{ key: string }>('/api/push').catch(() => ({ key: '' }));
      return info.key ? { ok: true } : { ok: false, reason: 'not-configured' };
    },
    permission(): Permission {
      return typeof Notification === 'undefined' ? 'unsupported' : (Notification.permission as Permission);
    },
    async enable() {
      const { key } = await get<{ key: string }>('/api/push');
      if (!key) return false;
      const perm = await Notification.requestPermission();
      debug('push.permission', { result: perm });
      if (perm !== 'granted') return false;
      const reg = await registration();
      if (!reg) return false;
      let sub = await reg.pushManager.getSubscription();
      // A key change on the server makes the old subscription useless.
      const current = sub?.options?.applicationServerKey;
      if (sub && current && btoa(String.fromCharCode(...new Uint8Array(current))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '') !== key.replace(/=+$/, '')) {
        await sub.unsubscribe(); sub = null;
      }
      if (!sub) sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: b64ToBytes(key) });
      const j = sub.toJSON();
      await post('/api/push/subscriptions', { endpoint: j.endpoint, keys: j.keys, device: deviceName() });
      debug('push.subscribed', { device: deviceName() });
      return true;
    },
    async disable() {
      const reg = await registration();
      const sub = await reg?.pushManager.getSubscription();
      if (!sub) return;
      await api('DELETE', '/api/push/subscriptions', { endpoint: sub.endpoint }).catch(() => {});
      await sub.unsubscribe().catch(() => {});
      debug('push.unsubscribed');
    },
    async enabled() {
      if (typeof Notification === 'undefined' || Notification.permission !== 'granted') return false;
      const reg = await registration();
      return !!(await reg?.pushManager.getSubscription());
    },
    async test() {
      const r = await post<{ delivered: number }>('/api/push/test');
      return r?.delivered ?? 0;
    },
    badge(count) {
      const n = navigator as any;
      try { if (count > 0) n.setAppBadge?.(count); else n.clearAppBadge?.(); } catch { /* unsupported */ }
    },
  },
};
