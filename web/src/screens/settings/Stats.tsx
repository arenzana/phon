// SPDX-License-Identifier: AGPL-3.0-or-later
// Stats: Week / Month / Year / All, bars, time saved and the year calendar
// (design: listening stats, layout A, "See all").
import { For, Show, createSignal } from 'solid-js';
import { createRequest } from '../../request';
import { t } from '../../i18n';
import { date, num, pct, speed } from '../../i18n/fmt';
import { Group, Page, SubHeader } from './parts';
import { Bars, Big, Heatmap } from './StatsParts';
import { Note } from './Profile';
import { RANGES, bigDuration, change, dayDate, fetchStats, shortDuration, type Stats as StatsData, type StatsRange } from './statsdata';

const RANGE_LABEL = { week: 'settings.stats.range.week', month: 'settings.stats.range.month', year: 'settings.stats.range.year', all: 'settings.stats.range.all' } as const;

export function Stats() {
  const [range, setRange] = createSignal<StatsRange>('year');
  const [stats] = createRequest(range, (r) => fetchStats(r));
  return (
    <Page>
      <SubHeader title={t('settings.stats.title')} back="/settings/profile" />
      <div class="st-seg" role="group" aria-label={t('settings.stats.a11y.range')}>
        <For each={RANGES}>{(r) => <button aria-pressed={range() === r ? 'true' : 'false'} onClick={() => setRange(r)}>{t(RANGE_LABEL[r])}</button>}</For>
      </div>
      <Show when={stats()}>
        {(s) => (
          <Show when={s().first_day || !s().history} fallback={<Note title={t('settings.stats.empty.title')} body={t('settings.stats.empty.body')} />}>
            <Body s={s()} />
          </Show>
        )}
      </Show>
    </Page>
  );
}

function heading(s: StatsData): string {
  const d = dayDate(s.from).getTime();
  switch (s.range) {
    case 'week': return t('settings.stats.listenedIn.week');
    case 'month': return t('settings.stats.listenedIn.month', { month: date(d, { month: 'long' }) });
    case 'year': return t('settings.stats.listenedIn.year', { year: String(dayDate(s.from).getFullYear()) });
    default: return s.first_day ? t('settings.stats.listenedIn.all', { date: date(dayDate(s.first_day).getTime(), { month: 'long', year: 'numeric' }) }) : t('settings.stats.range.all');
  }
}

function previous(s: StatsData): string {
  const from = dayDate(s.from);
  if (s.range === 'week') return t('settings.stats.prev.week');
  if (s.range === 'month') return date(new Date(from.getFullYear(), from.getMonth() - 1, 1, 12).getTime(), { month: 'long' });
  return String(from.getFullYear() - 1);
}

function Body(p: { s: StatsData }) {
  const s = () => p.s;
  const sub = () => {
    const parts: string[] = [];
    const c = s().range === 'all' ? null : change(s().listened_s, s().previous_listened_s);
    if (c !== null && c !== 0) parts.push(t(c > 0 ? 'settings.stats.compare.up' : 'settings.stats.compare.down', { pct: pct(Math.abs(c)), prev: previous(s()) }));
    if (s().days) parts.push(t('settings.stats.daysOf', { n: s().days_listened, total: s().days }));
    return parts.join(' · ');
  };
  const rows = () => [
    { label: t('settings.stats.atSpeed', { speed: speed(s().average_speed) }), v: s().saved.speed_s, color: 'var(--st-c1)' },
    { label: t('settings.stats.skipSilences'), v: s().saved.silence_s, color: 'var(--st-c2)' },
    { label: t('settings.stats.chaptersSkipped'), v: s().saved.skips_s, color: 'var(--st-c3)' },
  ];
  const max = () => Math.max(1, ...rows().map((r) => r.v));
  const foot = () => [t('settings.stats.skippedCount', { n: s().saved.skipped_chapters, count: num(s().saved.skipped_chapters) }), t('settings.stats.avgSpeed', { speed: speed(s().average_speed) })].join(' · ');
  const busiest = () => {
    const b = s().busiest_day;
    return b ? t('settings.stats.busiest', { date: date(dayDate(b.date).getTime(), { day: 'numeric', month: 'long' }), duration: shortDuration(b.listened_s) }) : '';
  };
  return (
    <>
      <div class="st-lbl" style="margin: 18px 4px 0">{heading(s())}</div>
      <div style="margin: 0 4px"><Big parts={bigDuration(s().listened_s)} size={34} /></div>
      <Show when={sub()}><div class="st-lbl" style="margin: 0 4px">{sub()}</div></Show>

      <div class="st-tile" style="margin-top: 14px; padding: 16px 16px 12px">
        <Bars bars={s().bars} today={s().today} />
      </div>

      <div class="grp st-grp"><span>{t('settings.stats.savedGroup')}</span><span class="st-acc st-total">{shortDuration(s().saved.total_s)}</span></div>
      <div class="box">
        <For each={rows()}>
          {(r) => (
            <div class="row st-saved-row">
              <span class="st-dot" style={{ background: r.color }} />
              <span style="font-size: 15px">{r.label}</span>
              <span class="val">{shortDuration(r.v)}</span>
              <div class="st-track" aria-hidden="true"><i style={{ width: `${(r.v / max()) * 100}%`, background: r.color }} /></div>
            </div>
          )}
        </For>
        <div class="row" style="min-height: 44px; font-size: 13px; color: var(--sub)">{foot()}</div>
      </div>

      <Group>{t('settings.stats.calendar')}</Group>
      <div class="st-tile">
        <Show when={busiest()}><div class="st-lbl" style="margin-bottom: 8px">{busiest()}</div></Show>
        <Heatmap year={s().calendar.year} days={s().calendar.days} today={s().today} />
      </div>
    </>
  );
}
