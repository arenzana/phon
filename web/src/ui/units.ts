// SPDX-License-Identifier: AGPL-3.0-or-later
// Sizes, money and "how long ago" as the Settings and admin pages write them.

/** "38.2 GB", "412 MB", "9 KB". */
export function bytes(n: number): string {
  if (!n || n < 0) return '0 MB';
  const gb = n / 1e9;
  if (gb >= 1) return (gb >= 100 ? Math.round(gb) : +gb.toFixed(1)) + ' GB';
  const mb = n / 1e6;
  if (mb >= 1) return (mb >= 10 ? Math.round(mb) : +mb.toFixed(1)) + ' MB';
  return Math.max(1, Math.round(n / 1e3)) + ' KB';
}

/** Millionths of a dollar as "$4.70". */
export const money = (micros: number) => '$' + (micros / 1e6).toFixed(2);
/** A cap: "$25", "$2.50". */
export const cap$ = (micros: number) => '$' + +(micros / 1e6).toFixed(2);

/** "Now", "Today", "Yesterday", "3 days ago", "12 Dec". */
export function ago(ms: number, now = Date.now()): string {
  if (!ms) return 'Never';
  if (now - ms < 5 * 60000) return 'Now';
  const day = (t: number) => { const d = new Date(t); return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime(); };
  const days = Math.round((day(now) - day(ms)) / 86400000);
  if (days <= 0) return 'Today';
  if (days === 1) return 'Yesterday';
  if (days < 30) return days + ' days ago';
  return new Date(ms).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: new Date(ms).getFullYear() === new Date(now).getFullYear() ? undefined : 'numeric' });
}

/** "3 weeks ago", "8 months ago", "2 years ago": for long quiet stretches. */
export function longAgo(ms: number, now = Date.now()): string {
  const days = Math.max(0, Math.floor((now - ms) / 86400000));
  const n = (v: number, unit: string) => (v === 1 ? `a ${unit} ago` : `${v} ${unit}s ago`);
  if (days < 14) return days <= 1 ? 'yesterday' : `${days} days ago`;
  if (days < 60) return n(Math.floor(days / 7), 'week');
  if (days < 365) return n(Math.floor(days / 30.4), 'month');
  return n(Math.floor(days / 365), 'year');
}
