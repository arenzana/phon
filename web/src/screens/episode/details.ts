// SPDX-License-Identifier: AGPL-3.0-or-later
import type { Chapter, Episode, Show } from '../../api';
import { duration } from '../../format';
import { cadence } from '../../ui/shows';
import type { Person } from './people';

// Reading the Podcasting 2.0 metadata of an episode and its show into what the
// episode info page shows. Every field is optional: publishers fill in little.

const arr = <T = any>(v: unknown): T[] => (Array.isArray(v) ? v : []);
const str = (v: unknown) => (typeof v === 'string' ? v.trim() : '');

export const art = (kind: 'episode' | 'show', id: number, px: number) => `/api/art/${kind}/${id}?s=${px}`;

/** "Today", "Wed", "12 Dec", "12 Dec 2025". */
export function dayLabel(ms: number, now = new Date()): string {
  const d = new Date(ms), today = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  if (ms >= today) return 'Today';
  if (ms >= today - 6 * 86400000) return d.toLocaleDateString(undefined, { weekday: 'short' });
  return d.toLocaleDateString(undefined, d.getFullYear() === now.getFullYear() ? { day: 'numeric', month: 'short' } : { day: 'numeric', month: 'short', year: 'numeric' });
}

function numbers(ep: Episode): { season: number; seasonName: string; episode: string } {
  const m = ep.meta ?? {};
  const season = ep.season || Number(m.season) || 0;
  const n = ep.number || Number(m.episode) || 0;
  return { season, seasonName: str(m.season_name), episode: str(m.episode_display) || (n ? String(n) : '') };
}

/** "S3 E214", "E214", "S3" or ''. */
export function shortNumber(ep: Episode): string {
  const { season, episode } = numbers(ep);
  return [season ? 'S' + season : '', episode ? 'E' + episode : ''].filter(Boolean).join(' ');
}

/** The Details row about the season: [key, value] or null. */
export function seasonRow(ep: Episode): [string, string] | null {
  const { season, seasonName, episode } = numbers(ep);
  const s = seasonName || (season ? 'Season ' + season : '');
  if (s && episode) return ['Season', `${s}, episode ${episode}`];
  if (s) return ['Season', s];
  if (episode) return ['Episode', 'Episode ' + episode];
  return null;
}

export const published = (ms: number) => new Date(ms).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' });

/** "1 h 45 m (1 h 38 m without skips)", or just the length when nothing is skipped. */
export function lengthText(total: number, chapters: Chapter[]): string {
  if (!total) return '';
  let skipped = 0;
  for (const c of chapters) if (c.skip && c.end > c.start) skipped += Math.min(c.end, total) - Math.max(0, c.start);
  const full = duration(total), kept = duration(total - skipped);
  return skipped >= 30 && kept !== full ? `${full} (${kept} without skips)` : full;
}

const DAYS: Record<string, string> = { MO: 'Mondays', TU: 'Tuesdays', WE: 'Wednesdays', TH: 'Thursdays', FR: 'Fridays', SA: 'Saturdays', SU: 'Sundays' };

/** "Weekly, Fridays" from podcast:updateFrequency; the gaps between recent episodes when the feed says nothing. */
export function frequency(show: Show | undefined, recent: number[]): string {
  const u = show?.meta?.update_frequency;
  if (u?.complete) return 'Complete';
  const rule = str(u?.rrule);
  if (rule) {
    const f = /FREQ=(\w+)/i.exec(rule)?.[1]?.toUpperCase(), n = Number(/INTERVAL=(\d+)/i.exec(rule)?.[1] ?? 1);
    const days = (/BYDAY=([\w,]+)/i.exec(rule)?.[1] ?? '').split(',').map((d) => DAYS[d.slice(-2).toUpperCase()]).filter(Boolean);
    const on = days.length === 1 ? ', ' + days[0] : days.length > 1 && days.length < 5 ? ', ' + days.slice(0, -1).join(', ') + ' and ' + days[days.length - 1] : '';
    let base = '';
    if (f === 'DAILY') base = n === 1 ? (days.length >= 5 ? 'Weekdays' : 'Daily') : `Every ${n} days`;
    else if (f === 'WEEKLY') base = n === 1 ? (days.length === 2 ? 'Twice a week' : days.length > 2 ? days.length + ' times a week' : 'Weekly') : n === 2 ? 'Every two weeks' : `Every ${n} weeks`;
    else if (f === 'MONTHLY') base = n === 1 ? 'Monthly' : `Every ${n} months`;
    else if (f === 'YEARLY') base = 'Yearly';
    if (base) return base === 'Weekdays' ? base : base + on;
  }
  return show?.frequency?.label || str(u?.text) || cadence(recent);
}

/** podcast:license: the SPDX id (or the publisher's words) and a link when there is one. */
export function license(ep: Episode, show: Show | undefined): { text: string; url: string } | null {
  const l = ep.meta?.license ?? show?.meta?.license;
  const text = str(l?.id), url = safeUrl(l?.url);
  return text || url ? { text: text || 'Licence', url } : null;
}

export function safeUrl(raw: unknown): string {
  try { const u = new URL(str(raw)); return u.protocol === 'https:' || u.protocol === 'http:' ? u.href : ''; } catch { return ''; }
}

export interface Place { name: string; full: string; sub: string; lat?: number; lon?: number; href: string }

/** "Longyearbyen, Svalbard" from a geocoder's long form ("Fredericksburg, Gillespie County, Texas, 78624, USA" → "Fredericksburg, Texas"). */
export function shortPlace(name: string): string {
  const parts: string[] = [];
  for (const p of name.split(',').map((s) => s.trim())) if (p && !/^\d[\d\s-]*$/.test(p) && !parts.includes(p)) parts.push(p);
  if (parts.length <= 2) return parts.join(', ');
  return parts[0] + ', ' + (parts.length === 3 ? parts[2] : parts[parts.length - 2]);
}

function osmLink(l: any, name: string): string {
  const m = /^([NWR])(\d+)/i.exec(str(l.osm));
  if (m) return `https://www.openstreetmap.org/${{ N: 'node', W: 'way', R: 'relation' }[m[1].toUpperCase() as 'N']}/${m[2]}`;
  const lat = Number(l.lat), lon = Number(l.lon);
  if (isFinite(lat) && isFinite(lon) && (lat || lon)) return `https://www.openstreetmap.org/?mlat=${lat}&mlon=${lon}#map=12/${lat}/${lon}`;
  return 'https://www.openstreetmap.org/search?query=' + encodeURIComponent(name);
}

/** The episode's places, then the show's, without repeats. */
export function places(ep: Episode, show: Show | undefined): Place[] {
  const out: Place[] = [], seen = new Set<string>();
  const add = (list: any[], own: boolean) => {
    for (const l of list) {
      const full = str(l?.name);
      const lat = Number(l?.lat), lon = Number(l?.lon), has = isFinite(lat) && isFinite(lon) && (lat !== 0 || lon !== 0);
      if (!full && !has) continue;
      const key = full.toLowerCase() || `${lat.toFixed(3)},${lon.toFixed(3)}`;
      if (seen.has(key)) continue;
      seen.add(key);
      const creator = str(l?.rel).toLowerCase() === 'creator';
      out.push({
        name: full ? shortPlace(full) : `${lat.toFixed(3)}, ${lon.toFixed(3)}`, full: full || `${lat}, ${lon}`,
        sub: creator ? (own ? 'Where the episode was recorded' : 'Where the show is recorded') : 'Mentioned',
        lat: has ? lat : undefined, lon: has ? lon : undefined, href: osmLink(l ?? {}, full),
      });
    }
  };
  add(arr(ep.meta?.locations), true);
  add(arr(show?.meta?.locations), false);
  return out;
}

/** Map positions inside the 358 × 140 card drawing, in the order of `ps`; one place sits where the artboard draws it. */
export function mapDots(ps: Place[]): { x: number; y: number; i: number }[] {
  const pts = ps.map((p, i) => ({ p, i })).filter((d) => d.p.lat !== undefined);
  if (!pts.length) return [];
  if (pts.length === 1) return [{ x: 228, y: 46, i: pts[0].i }];
  const lons = pts.map((d) => d.p.lon!), lats = pts.map((d) => d.p.lat!);
  const [x0, x1, y0, y1] = [Math.min(...lons), Math.max(...lons), Math.min(...lats), Math.max(...lats)];
  const sx = x1 - x0 || 1, sy = y1 - y0 || 1;
  return pts.map((d) => ({
    x: x1 === x0 ? 179 : 48 + ((d.p.lon! - x0) / sx) * 262,
    y: y1 === y0 ? 70 : 28 + ((y1 - d.p.lat!) / sy) * 84,
    i: d.i,
  }));
}

/** podcast:person of the episode, or of the show when the episode names nobody (as the server does). */
/** podcast:person, the episode's own or else the show's. Pictures come
 *  through Phon (/api/art/episode/{id}/person/{n}): never from the publisher. */
export function persons(ep: Episode, show: Show | undefined): Person[] {
  const own = arr<Person>(ep.meta?.persons).filter((p) => str(p?.name));
  const list = own.length ? own : arr<Person>(show?.meta?.persons).filter((p) => str(p?.name));
  return list.map((p, i) => ({ ...p, image: safeUrl(p.image) ? `/api/art/episode/${ep.id}/person/${i}?s=256` : undefined }));
}

/** The person a speaker name is, by name (case and spacing ignored). */
export function personNamed(list: Person[], name?: string): Person | undefined {
  const k = (s?: string) => (s ?? '').toLowerCase().replace(/\s+/g, ' ').trim();
  const n = k(name);
  if (!n) return undefined;
  const full = list.find((p) => k(p.name) === n);
  if (full || n.includes(' ')) return full;
  // A first name only ("Kevin", as Buzzsprout labels speakers): the one person who has it.
  const byFirst = list.filter((p) => k(p.name).split(' ')[0] === n);
  return byFirst.length === 1 ? byFirst[0] : undefined;
}

export interface Link { url: string; text: string }

/** Every podcast:funding link, the episode's then the show's, once each. */
export function funding(ep: Episode | undefined, show: Show | undefined): Link[] {
  const out: Link[] = [];
  for (const f of [...arr(ep?.meta?.funding), ...arr(show?.meta?.funding)]) {
    const url = safeUrl(f?.url);
    if (url && !out.some((x) => x.url === url)) out.push({ url, text: str(f?.text) || new URL(url).hostname.replace(/^www\./, '') });
  }
  return out;
}

/** podcast:contentLink: the same episode elsewhere ("Watch on YouTube"). */
export function contentLinks(meta: Record<string, any> | undefined): Link[] {
  const out: Link[] = [];
  for (const c of arr(meta?.content_links)) {
    const url = safeUrl(c?.url);
    if (!url || out.some((x) => x.url === url)) continue;
    const host = new URL(url).hostname.replace(/^www\./, '');
    const fallback = /(^|\.)(youtube\.com|youtu\.be)$/.test(host) ? 'Watch on YouTube' : /(^|\.)vimeo\.com$/.test(host) ? 'Watch on Vimeo' : 'Read the article';
    out.push({ url, text: str(c?.text) || fallback });
  }
  return out;
}

/** The show's podcast:trailer entries that have audio, with their index (the server's /trailers/{n}). */
export function trailers(show: Show | undefined): { n: number; title: string }[] {
  return arr(show?.meta?.trailers).map((t, n) => ({ n, title: str(t?.title) || 'Trailer', ok: !!safeUrl(t?.url) })).filter((t) => t.ok).map(({ n, title }) => ({ n, title }));
}

export interface Bite { start: number; duration: number; title: string }

export function soundbite(ep: Episode): Bite | null {
  for (const b of arr(ep.meta?.soundbites)) {
    const start = Number(b?.start), d = Number(b?.duration);
    if (isFinite(start) && start >= 0 && (!ep.duration || start < ep.duration)) return { start, duration: isFinite(d) && d > 0 ? d : 30, title: str(b?.title) };
  }
  return null;
}
