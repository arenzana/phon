// SPDX-License-Identifier: AGPL-3.0-or-later
// Pieces of the Profile and Stats screens (design: listening stats, layout A).
import { For, Show, createSignal } from 'solid-js';
import type { JSX } from '@solidjs/web';
import { t } from '../../i18n';
import { date } from '../../i18n/fmt';
import { showArt } from '../../art';
import { bigDuration, dayDate, hoursLabel, level, shortDuration, yearDays, type Stats } from './statsdata';
import './stats.css';

/** A serif number with a smaller second part ("34h 57m", "312h"). */
export function Big(p: { parts: [string, string]; accent?: boolean; size?: number }) {
  return (
    <div class={{ 'st-num': true, 'st-acc': !!p.accent }} style={p.size ? { 'font-size': `${p.size}px` } : undefined}>
      {p.parts[0]}<Show when={p.parts[1]}><small>{p.parts[1]}</small></Show>
    </div>
  );
}

export function Tile(p: { label: string; children: JSX.Element; note?: string; wide?: boolean; right?: string }) {
  return (
    <div class={{ 'st-tile': true, wide: !!p.wide }}>
      <div class="st-head"><span class="st-lbl">{p.label}</span><Show when={p.right}><span class="st-lbl">{p.right}</span></Show></div>
      {p.children}
      <Show when={p.note}><div class="st-lbl">{p.note}</div></Show>
    </div>
  );
}

const SAVED = [
  { key: 'speed_s', label: 'settings.stats.speed', color: 'var(--st-c1)' },
  { key: 'silence_s', label: 'settings.stats.silences', color: 'var(--st-c2)' },
  { key: 'skips_s', label: 'settings.stats.skips', color: 'var(--st-c3)' },
] as const;

/** The three-part bar of time saved, with its legend. */
export function SavedBar(p: { saved: Stats['saved']; legend?: boolean }) {
  const label = () => t('settings.stats.a11y.saved', { speed: shortDuration(p.saved.speed_s), silence: shortDuration(p.saved.silence_s), skips: shortDuration(p.saved.skips_s) });
  return (
    <>
      <div class="st-sbar" role="img" aria-label={label()}>
        <Show when={p.saved.total_s > 0} fallback={<i style={{ flex: 1, background: 'var(--track)' }} />}>
          <For each={SAVED}>{(s) => <Show when={p.saved[s.key] > 0}><i style={{ flex: p.saved[s.key], background: s.color }} /></Show>}</For>
        </Show>
      </div>
      <Show when={p.legend !== false}>
        <div class="st-leg" aria-hidden="true">
          <For each={SAVED}>{(s) => <div><span class="st-dot" style={{ background: s.color }} />{t(s.label)}<b>{shortDuration(p.saved[s.key])}</b></div>}</For>
        </div>
      </Show>
    </>
  );
}

/** The wide "Time saved by Phon" tile. */
export function SavedTile(p: { stats: Stats; right: string }) {
  return (
    <Tile wide label={t('settings.stats.saved')} right={p.right}>
      <Big parts={bigDuration(p.stats.saved.total_s)} accent size={36} />
      <SavedBar saved={p.stats.saved} />
    </Tile>
  );
}

/** A show's artwork, or its initial when there is none (a show no longer followed has no artwork route). */
export function ShowArt(p: { id: number; title: string; size: number }) {
  const [broken, setBroken] = createSignal(false);
  return (
    <Show when={!broken()} fallback={<span class="st-art st-initial" style={{ width: `${p.size}px`, height: `${p.size}px` }} aria-hidden="true">{(p.title || '?').trim().charAt(0).toUpperCase()}</span>}>
      <img class="st-art" src={showArt(p.id, p.size)} alt="" loading="lazy" width={p.size} height={p.size} onError={() => setBroken(true)} />
    </Show>
  );
}

/** Top shows: artwork, title, a bar against the first, hours. */
export function TopShows(p: { shows: Stats['top_shows']; limit?: number }) {
  const list = () => p.shows.slice(0, p.limit ?? 10);
  const max = () => Math.max(1, ...list().map((s) => s.listened_s));
  return (
    <div class="box">
      <For each={list()}>
        {(s) => (
          <div class="row" style="min-height: 62px">
            <ShowArt id={s.show_id} title={s.title} size={40} />
            <div style="flex: 1; min-width: 0">
              <div class="ellipsis" style="font-size: 15px; font-weight: 600">{s.title}</div>
              <div class="st-pbar" aria-hidden="true"><i style={{ width: `${(s.listened_s / max()) * 100}%` }} /></div>
            </div>
            <span class="val">{hoursLabel(s.listened_s)}</span>
          </div>
        )}
      </For>
    </div>
  );
}

/** The year calendar: a square per day, Monday-first weeks as columns. */
export function Heatmap(p: { year: number; days: Stats['calendar']['days']; today: string; labels?: boolean }) {
  const C = 6, G = 1.4, top = p.labels === false ? 0 : 9;
  const byDay = () => new Map(p.days.map((d) => [d.date, d.listened_s]));
  const cells = () => {
    const all = yearDays(p.year), first = (dayDate(all[0]).getDay() + 6) % 7, m = byDay();
    return all.map((d, i) => {
      const k = i + first;
      return { d, x: Math.floor(k / 7) * (C + G), y: top + (k % 7) * (C + G), lv: d > p.today ? -1 : level(m.get(d) ?? 0) };
    });
  };
  const months = () => Array.from({ length: 12 }, (_, i) => {
    const d = new Date(p.year, i, 1, 12), first = (new Date(p.year, 0, 1, 12).getDay() + 6) % 7;
    const doy = Math.round((d.getTime() - new Date(p.year, 0, 1, 12).getTime()) / 86_400_000);
    return { x: Math.floor((doy + first) / 7) * (C + G) + 1, label: date(d.getTime(), { month: 'narrow' }) };
  });
  const width = 54 * (C + G), height = top + 7 * (C + G);
  return (
    <svg class="st-chart" viewBox={`0 0 ${width} ${height}`} role="img" aria-label={t('settings.stats.a11y.calendar', { year: String(p.year), n: p.days.length })}>
      <Show when={top}><For each={months()}>{(m) => <text x={m.x} y="6.5" font-size="6">{m.label}</text>}</For></Show>
      <For each={cells()}>
        {(c) => c.lv < 0
          ? <rect x={c.x} y={c.y} width={C} height={C} rx="1.4" fill="none" stroke="var(--st-h0)" stroke-width=".7" />
          : <rect x={c.x} y={c.y} width={C} height={C} rx="1.4" fill={`var(--st-h${c.lv})`} />}
      </For>
    </svg>
  );
}

/** Bars per day, month or year; the current one is highlighted. */
export function Bars(p: { bars: Stats['bars']; today: string }) {
  const items = () => p.bars.items;
  const label = (k: string, i: number) => {
    const d = dayDate(k);
    if (p.bars.unit === 'year') return k;
    if (p.bars.unit === 'month') return date(d.getTime(), { month: 'narrow' });
    if (items().length <= 7) return date(d.getTime(), { weekday: 'narrow' });
    return i % 7 === 0 ? String(d.getDate()) : '';
  };
  const current = (k: string) => p.today.startsWith(k) || (p.bars.unit === 'day' && k === p.today);
  const geo = () => {
    const n = items().length, W = 300, h = 110, gp = n > 12 ? 3 : n > 8 ? 8 : 16, bw = (W - gp * (n - 1)) / n, ch = h - 18;
    const mx = Math.max(1, ...items().map((b) => b.listened_s)) * 1.1;
    return { W, h, gp, bw, ch, mx };
  };
  const aria = () => t('settings.stats.a11y.bars', { list: items().filter((b) => b.listened_s > 0).map((b, i) => `${p.bars.unit === 'day' ? date(dayDate(b.key).getTime(), { day: 'numeric', month: 'short' }) : label(b.key, i)}: ${shortDuration(b.listened_s)}`).join(', ') || '0' });
  return (
    <svg class="st-chart" viewBox={`0 0 ${geo().W} ${geo().h}`} role="img" aria-label={aria()}>
      <For each={items()}>
        {(b, i) => {
          const g = geo(), x = i() * (g.bw + g.gp), bh = Math.max(b.listened_s ? 3 : 0, (b.listened_s / g.mx) * g.ch), on = current(b.key);
          return (
            <>
              <Show when={b.listened_s} fallback={<rect x={x} y={g.ch - 3} width={g.bw} height="3" rx="1.5" fill="var(--st-h0)" />}>
                <rect x={x} y={g.ch - bh} width={g.bw} height={bh} rx={Math.min(5, g.bw / 3)} fill={on ? 'var(--st-h4)' : 'var(--st-h2)'} />
              </Show>
              <text x={x + g.bw / 2} y={g.h - 2} font-size="10" text-anchor="middle" style={on ? 'fill: var(--ink); font-weight: 700' : undefined}>{label(b.key, i())}</text>
            </>
          );
        }}
      </For>
    </svg>
  );
}
