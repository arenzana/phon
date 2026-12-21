// SPDX-License-Identifier: AGPL-3.0-or-later
import { createEffect, createRoot, createSignal } from 'solid-js';
import { put, type Episode } from '../../api';
import { audioState, current, load, pause, play, playing, position, seekTo } from '../../player';

// Playing from a moment of an episode (a timestamp in the notes) and playing a
// publisher's soundbite: the engine plays the episode from `start` and is
// stopped at the end of the clip, then put back where the listener was.

export interface Soundbite { start: number; duration?: number; title?: string }

/** Plays the episode from a source time, without reloading it when it is already in the player. */
export function playAt(ep: Episode, seconds: number) {
  if (current()?.id === ep.id && (audioState() === 'ready' || audioState() === 'original')) { seekTo(seconds); play(); }
  else load(ep, { at: seconds });
}

export const [clip, setClip] = createSignal<{ id: number; start: number; end: number } | null>(null);
let resumeAt = 0;
let started = false;

export function playClip(ep: Episode, s: Soundbite) {
  const was = clip();
  // A clip already playing in this episode goes back to resumeAt first (position() reads that only after the update).
  const back = was && current()?.id === was.id ? resumeAt : position();
  if (was) stopClip();
  resumeAt = current()?.id === ep.id ? back : ep.position;
  started = false;
  playAt(ep, s.start);
  setClip({ id: ep.id, start: s.start, end: s.start + (s.duration && s.duration > 0 ? s.duration : 30) });
}

/** Ends the clip and returns the episode to where it was before. */
export function stopClip() {
  const c = clip();
  if (!c) return;
  setClip(null);
  if (current()?.id !== c.id) return;
  pause();
  seekTo(resumeAt);
  put(`/api/episodes/${c.id}/position`, { position: resumeAt, at: Date.now() }).catch(() => {});
}

createRoot(() => {
  createEffect(() => {
    const c = clip();
    if (!c) return null;
    if (current()?.id !== c.id || audioState() === 'error') return { c, gone: true } as const;
    return { c, gone: false, p: position(), playing: playing() } as const;
  }, (s) => {
    if (!s) return;
    if (s.gone) { setClip(null); return; } // something else was started, or it cannot play
    if (s.playing) started = true;
    else if (started) { stopClip(); return; } // paused from the dock or the lock screen
    if (s.p >= s.c.end || s.p < s.c.start - 1) stopClip();
  });
});
