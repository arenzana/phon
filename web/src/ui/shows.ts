// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Show } from '../api';
import { longAgo } from './units';
import { t } from '../i18n';

/** Cached, resized artwork from the server (ask for about twice the size shown). */
export const art = (episodeId: number, size: number) => `/api/art/episode/${episodeId}?s=${size}`;
export const showArt = (showId: number, size: number) => `/api/art/show/${showId}?s=${size}`;

/** "Weekly", "Twice a week", … from the gaps between the newest episodes; '' when there is no pattern. */
export function cadence(times: number[]): string {
  const ts = times.filter(Boolean).sort((a, b) => b - a);
  if (ts.length < 3) return '';
  const gaps = ts.slice(0, -1).map((v, i) => (v - ts[i + 1]) / 86400000).sort((a, b) => a - b);
  const g = gaps[Math.floor(gaps.length / 2)];
  if (g <= 1.6) return t('show.freq.daily');
  if (g <= 5) return t('show.freq.twiceAWeek');
  if (g <= 10) return t('show.freq.weekly');
  if (g <= 20) return t('show.freq.everyTwoWeeks');
  if (g <= 45) return t('show.freq.monthly');
  return '';
}

/** How often a show publishes, as the server works it out (feed, else the episodes). */
export const frequency = (s: Show) => s.frequency?.label ?? '';

/** The quiet-show line for the show page: "Dormant · last episode 8 months ago · checked daily". */
export function statusLine(s: Show): string {
  if (s.status !== 'dormant' && s.status !== 'finished') return '';
  const parts = [s.status === 'dormant' ? t('show.status.dormant') : t('show.status.finished')];
  if (s.last_episode_at) parts.push(t('show.status.lastEpisode', { when: longAgo(s.last_episode_at) }));
  parts.push(s.status === 'dormant' ? t('show.status.checkedDaily') : t('show.status.checkedWeekly'));
  return parts.join(' · ');
}
