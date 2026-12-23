// SPDX-License-Identifier: AGPL-3.0-or-later
// The JSON API. Every state-changing request carries X-Phon, which the
// server requires (a cross-site form cannot set it).

export interface Palette { background: string; ink: string; accent: string; dark: boolean }

export interface User {
  id: number; name: string; is_admin: boolean;
  theme: 'paper' | 'snow' | 'night' | 'slate' | 'system'; accent: string; icon: 'dark' | 'light';
  settings: Record<string, any>; seq: number; created_at: number;
}

export type EpisodeState = 'none' | 'inbox' | 'queued' | 'snoozed' | 'dismissed' | 'played';

export interface Episode {
  id: number; show_id: number; show_title: string; title: string; description?: string; link?: string;
  published_at: number; duration: number; image_url: string; season?: number; number?: number; kind: string;
  has_audio: boolean; palette?: Palette; meta?: Record<string, any>;
  state: EpisodeState; snooze_until?: number; queue_pos?: number; position: number; position_at?: number;
  played_at?: number; state_at?: number;
  /** What the server prepared ahead: 1 downloaded and rendered, 2 everything (devices download it too). */
  prepared?: number;
  spoken_language?: string;
  /** Swear words in the transcript; null until there is one. */
  profanity_count?: number | null;
}

export interface Show {
  id: number; title: string; author: string; description?: string; link?: string; image_url: string;
  language?: string; private: boolean; palette?: Palette; meta?: Record<string, any>;
  last_episode_at: number; last_error?: string; unplayed: number; episodes: number;
  sends_to_queue: boolean; remember_skips: boolean; notify: boolean; audio?: Record<string, any> | null; tags?: string[];
  frequency?: { label: string; days: number; source: 'feed' | 'episodes'; complete: boolean };
  /** dormant: no episode for a long while (polled daily); finished: podcast:complete (weekly). */
  status?: 'active' | 'dormant' | 'finished'; check_interval?: number;
  /** "Prepare new episodes": auto (learned), always, never. play_share: the learned share of new episodes played (0..1), once known. */
  prepare?: 'auto' | 'always' | 'never'; play_share?: number;
  /** Sound processing and Skip silences for this show: null follows the user's default; effective_* is the resolved value. */
  sound_processing?: boolean | null; skip_silences?: boolean | null;
  effective_sound_processing?: boolean; effective_skip_silences?: boolean;
}

/** A show from a directory (trending, podroll, recommended); show_id when the user follows it. */
export interface DirectoryShow extends SearchResult {
  show_id?: number; feed_guid?: string; recommended_by?: { id: number; title: string }[];
}

export interface Bookmark {
  id: number; episode_id: number; client_id?: string; position: number; note: string; at: number; created_at: number;
  deleted?: boolean; seq: number; show_id: number; episode_title: string; show_title: string;
}

export interface Chapter {
  id: number; source: string; kind: 'content' | 'intro' | 'outro' | 'jingle' | 'ad' | 'sponsor';
  title: string; start: number; end: number; url?: string; image_url?: string; confidence: number;
  skip: boolean; skip_by: 'choice' | 'rule' | 'default';
}

export interface TranscriptSegment { start: number; end: number; speaker?: string; speaker_id?: string; text: string }
export interface TranscriptSpeaker { id: string; name: string; by: 'you' | 'intro' | 'voice' | 'only' | 'ai' | 'default'; share: number }
/** A voice the user's names taught the server (GET /api/voices); never the voice data. */
export interface Voice { id: number; show_id: number; show_title: string; name: string; episodes: number; ready: boolean; updated_at: number }
export interface Transcript {
  source: 'feed' | 'stt'; engine: string; language: string; timed: boolean; segments: TranscriptSegment[]; created_at: number;
  speakers?: TranscriptSpeaker[];
}

export interface Range { start: number; end: number }
export interface AudioStatus {
  state: 'ready' | 'preparing' | 'original' | 'failed'; error?: string; // error with 'original': the render failed, the original is all there will be
  /** Wake-word protection and bleeping in this rendition: 'waiting' until a word-timed transcript exists. */
  protection?: 'off' | 'waiting' | 'on';
  /** Preparation steps not done yet, in order: download, analysis, transcript, speakers, chapters, ads. */
  pending?: string[];
  /** 'needs_key': chapters are missing only because nobody's AI key pays for this episode. */
  chapters_hint?: 'needs_key';
  /** The processed copy (std1). timeline is only on statuses stored by older versions, for trimmed downloads not replaced yet. */
  rendition?: { key: string; bytes: number; content_type: string; duration: number; timeline?: Range[]; settings?: Record<string, any> };
  /** 'off': Sound processing is off for this show; the original is the final audio and no rendition will come. */
  processing?: 'off';
  /** What Skip silences jumps over: [start, end] pairs, sorted, original seconds, already shrunk by the kept edges. Absent until analysed. */
  silences?: [number, number][];
  /** The silence map's version; this client reads 1. */
  silences_v?: number;
  /** The analysis exists (GET /analysis answers without queueing it). */
  analysis?: boolean;
}

export interface SearchResult {
  title: string; author: string; description?: string; image_url: string; feed_url: string; episodes?: number; source: string;
}

export class ApiError extends Error {
  constructor(public status: number, message: string) { super(message); }
}

/** Called when the server says the session is gone. */
export let onSignedOut: () => void = () => {};
export function setOnSignedOut(fn: () => void) { onSignedOut = fn; }

/** This browser's device id: random, made once, kept. The server needs it for
 * Desert Ant Voz's licence (one licence per end-user device). */
export function deviceId(): string {
  try {
    let id = localStorage.getItem('wilco.device');
    if (!id) { id = crypto.randomUUID(); localStorage.setItem('wilco.device', id); }
    return id;
  } catch { return ''; }
}

export async function api<T = unknown>(method: string, path: string, body?: unknown, raw?: BodyInit): Promise<T> {
  const headers: Record<string, string> = {};
  const dev = deviceId();
  if (dev) headers['Phon-Device'] = dev;
  if (method !== 'GET') headers['X-Phon'] = '1';
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  let res: Response;
  try {
    res = await fetch(path, { method, headers, credentials: 'same-origin', body: raw ?? (body !== undefined ? JSON.stringify(body) : undefined) });
  } catch {
    throw new ApiError(0, 'offline');
  }
  if (res.status === 401 && !path.startsWith('/api/auth/')) onSignedOut();
  if (res.status === 204 || res.status === 202 && res.headers.get('Content-Length') === '0') return undefined as T;
  const text = await res.text();
  let data: any;
  try { data = text ? JSON.parse(text) : undefined; } catch { data = undefined; }
  if (!res.ok) throw new ApiError(res.status, data?.error ?? 'something went wrong');
  return data as T;
}

export const get = <T>(path: string) => api<T>('GET', path);
export const post = <T>(path: string, body?: unknown) => api<T>('POST', path, body ?? {});
export const put = <T>(path: string, body?: unknown) => api<T>('PUT', path, body ?? {});
export const patch = <T>(path: string, body?: unknown) => api<T>('PATCH', path, body ?? {});
export const del = <T>(path: string) => api<T>('DELETE', path, {});
