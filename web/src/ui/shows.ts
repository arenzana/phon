// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Show } from '../api';
import { longAgo } from './units';

/** Cached, resized artwork from the server (ask for about twice the size shown). */
export const art = (episodeId: number, size: number) => `/api/art/episode/${episodeId}?s=${size}`;
export const showArt = (showId: number, size: number) => `/api/art/show/${showId}?s=${size}`;

/** "Weekly", "Twice a week", … from the gaps between the newest episodes; '' when there is no pattern. */
export function cadence(times: number[]): string {
  const t = times.filter(Boolean).sort((a, b) => b - a);
  if (t.length < 3) return '';
  const gaps = t.slice(0, -1).map((v, i) => (v - t[i + 1]) / 86400000).sort((a, b) => a - b);
  const g = gaps[Math.floor(gaps.length / 2)];
  if (g <= 1.6) return 'Daily';
  if (g <= 5) return 'Twice a week';
  if (g <= 10) return 'Weekly';
  if (g <= 20) return 'Every two weeks';
  if (g <= 45) return 'Monthly';
  return '';
}

/** How often a show publishes, as the server works it out (feed, else the episodes). */
export const frequency = (s: Show) => s.frequency?.label ?? '';

/** The quiet-show line for the show page: "Dormant · last episode 8 months ago · checked daily". */
export function statusLine(s: Show): string {
  if (s.status !== 'dormant' && s.status !== 'finished') return '';
  const parts = [s.status === 'dormant' ? 'Dormant' : 'Finished'];
  if (s.last_episode_at) parts.push('last episode ' + longAgo(s.last_episode_at));
  parts.push(s.status === 'dormant' ? 'checked daily' : 'checked weekly');
  return parts.join(' · ');
}
