// SPDX-License-Identifier: AGPL-3.0-or-later
// Server "audio" events (SSE, see docs/api.md): an episode's audio became
// playable on the server ("original" or "ready" with the rendition key).
// state.ts receives them; the player and the downloader react, so neither
// has to poll.
export interface AudioEvent { episode_id: number; state: 'original' | 'ready'; key?: string }

const listeners = new Set<(a: AudioEvent) => void>();
export function onAudioEvent(fn: (a: AudioEvent) => void) { listeners.add(fn); return () => listeners.delete(fn); }
export function emitAudioEvent(a: AudioEvent) { for (const fn of listeners) { try { fn(a); } catch { /* one listener must not stop the others */ } } }

// Server "episode" events (SSE, docs/api.md "Live preparation"): one piece of
// an episode's preparation arrived, so a player open on it refetches just
// that piece. progress only comes with "download" while bytes arrive.
export type EpisodeWhat = 'download' | 'analysis' | 'transcript' | 'speakers' | 'language' | 'chapters' | 'ads' | 'fixes' | 'word_spans' | 'profanity' | 'render' | 'failed';
export interface EpisodeEvent { episode_id: number; what: EpisodeWhat; progress?: number; step?: string }

const epListeners = new Set<(e: EpisodeEvent) => void>();
export function onEpisodeEvent(fn: (e: EpisodeEvent) => void) { epListeners.add(fn); return () => epListeners.delete(fn); }
export function emitEpisodeEvent(e: EpisodeEvent) { for (const fn of epListeners) { try { fn(e); } catch { /* one listener must not stop the others */ } } }
