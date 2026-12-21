// SPDX-License-Identifier: AGPL-3.0-or-later
import { createSignal } from 'solid-js';
import { ApiError } from '../../api';
import { platform } from '../../platform';

// Notifications for this device, through the platform interface (Web Push
// today, a native shell later). Permission is only asked from a tap.
export type PushState = 'loading' | 'unavailable' | 'blocked' | 'off' | 'on';
export const [pushState, setPushState] = createSignal<PushState>('loading');

const n = platform.notifications;

export async function checkPush() {
  try {
    const s = await n.supported();
    if (!s.ok) return setPushState('unavailable');
    if (n.permission() === 'denied') return setPushState('blocked');
    setPushState((await n.enabled()) ? 'on' : 'off');
  } catch {
    setPushState('unavailable');
  }
}

/** Turns notifications on (call from a tap) or off for this device. */
export async function setPush(on: boolean) {
  if (on) {
    const ok = await n.enable();
    setPushState(ok ? 'on' : n.permission() === 'denied' ? 'blocked' : 'off');
  } else {
    await n.disable();
    setPushState('off');
  }
}

/** Sends a test notification; null when the server has no push configured. */
export async function testPush(): Promise<number | null> {
  try {
    return await n.test();
  } catch (e) {
    if (e instanceof ApiError && e.status === 503) return null;
    throw e;
  }
}
