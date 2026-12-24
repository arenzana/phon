// SPDX-License-Identifier: AGPL-3.0-or-later
import { me, library, setLibrary, patchSettings } from '../../state';
import { patch, type Show } from '../../api';

// Sound processing and Skip silences (notes/audio SOUND-REDESIGN.md, docs/api.md).
// Two settings, each with a global default (settings.sound_processing,
// settings.skip_silences, merged per key) and a per-show value on the
// subscription (null follows the default). The server resolves them into
// effective_* on each show. The web writes only these two keys: never
// settings.audio or a show's audio, which belong to old native builds.

export type SoundKey = 'sound_processing' | 'skip_silences';

/** Without a stored default: processing on, Skip silences off (the server's defaults). */
const FALLBACK: Record<SoundKey, boolean> = { sound_processing: true, skip_silences: false };

const showOf = (showId: number) => library().find((s) => s.id === showId);

/** The user's default for one setting. */
export function soundDefault(key: SoundKey): boolean {
  const v = me()?.settings?.[key];
  return typeof v === 'boolean' ? v : FALLBACK[key];
}

/** The show's own value: true, false, or null when it follows the default (also for shows the user doesn't follow). */
export function soundOwn(showId: number, key: SoundKey): boolean | null {
  const v = showOf(showId)?.[key];
  return typeof v === 'boolean' ? v : null;
}

/** What applies to this show: its own value, else the default. */
export function soundEffective(showId: number, key: SoundKey): boolean {
  return soundOwn(showId, key) ?? soundDefault(key);
}

const withValue = (s: Show, key: SoundKey, v: boolean | null): Show => ({ ...s, [key]: v, [`effective_${key}`]: v ?? soundDefault(key) });

/**
 * Sets one setting for a show (null = follow the default). For an episode of
 * a show the user doesn't follow there is no subscription to hold it, so a
 * value goes to the default instead, as speed does.
 */
export async function setShowSound(showId: number, key: SoundKey, v: boolean | null): Promise<void> {
  const sh = showOf(showId);
  if (!sh) {
    if (v !== null) await patchSettings({ [key]: v });
    return;
  }
  const before = sh;
  const put = (next: Show) => setLibrary((list) => list.map((s) => (s.id === showId ? next : s)));
  put(withValue(sh, key, v));
  try {
    const fresh = await patch<Show>(`/api/shows/${showId}`, { [key]: v, at: Date.now() });
    if (fresh && typeof fresh === 'object' && fresh.id === showId) put({ ...withValue(sh, key, v), ...fresh });
  } catch (e) {
    put(before);
    throw e;
  }
}

/** Sets the user's default for one setting. */
export function setSoundDefault(key: SoundKey, v: boolean) {
  return patchSettings({ [key]: v });
}

/** The swearing mode for a show (read only: the bleep settings are unchanged, see SOUND-REDESIGN.md open question 3). */
export function bleepMode(showId: number): string {
  const own = (showOf(showId)?.audio as Record<string, any> | null | undefined)?.bleep;
  return String(own || me()?.settings?.audio?.bleep || 'off');
}

/** Speed, remembered per show (the engine reads settings.speeds[showId]). */
export function saveSpeed(showId: number, r: number) {
  return patchSettings({ speeds: { [showId]: r } });
}
