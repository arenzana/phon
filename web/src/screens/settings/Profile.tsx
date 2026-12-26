// SPDX-License-Identifier: AGPL-3.0-or-later
// Profile: who you are and your listening at a glance (design: listening
// stats, layout A, without the Year in Phon card). "See all" opens Stats.
import { Show } from 'solid-js';
import { createRequest } from '../../request';
import { me } from '../../state';
import { link } from '../../router';
import { t } from '../../i18n';
import { date, pct, sinceMonth, weekday, weekdayAfterSince } from '../../i18n/fmt';
import type { User } from '../../api';
import { Chevron, Group, Page, SubHeader, setSettings } from './parts';
import { Big, Heatmap, SavedBar, SavedTile, Tile, TopShows } from './StatsParts';
import { bigDuration, dayDate, daysBetween, fetchStats, shortDuration, type Stats } from './statsdata';

const Mark = () => (
  <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="12" cy="12" r="10" /><circle cx="12" cy="12" r="6" /><circle cx="12" cy="12" r="2" fill="currentColor" /></svg>
);

/** A card with the target mark: empty and off states. */
export function Note(p: { title: string; body: string; action?: { label: string; run: () => void } }) {
  return (
    <div class="st-tile st-note">
      <span class="st-mark"><Mark /></span>
      <div style="min-width: 0">
        <div style="font-size: 15px; font-weight: 600">{p.title}</div>
        <div class="st-lbl" style="margin-top: 2px; font-size: 14px">{p.body}</div>
        <Show when={p.action}>
          <button class="st-link" onClick={() => p.action!.run()} style="margin-top: 8px; border: 0; background: none; padding: 0; font: inherit; font-size: 15px; font-weight: 600; color: var(--accent-text); cursor: pointer">{p.action!.label}</button>
        </Show>
      </div>
    </div>
  );
}

export function Profile() {
  const u = () => me() as User;
  const [stats, { refetch }] = createRequest(() => fetchStats('year'));
  const since = () => (u().created_at ? sinceMonth(u().created_at) : '');
  const isNew = (s: Stats) => !!s.first_day && daysBetween(s.first_day, s.today) < 7;
  const turnOn = () => { void setSettings({ listening_history: true })?.then(() => refetch()); };
  const offNote = () => <Note title={t('settings.stats.off.title')} body={t('settings.stats.off.body')} action={{ label: t('settings.stats.off.turnOn'), run: turnOn }} />;
  return (
    <Page>
      <SubHeader title={t('settings.profile.title')} />
      <div class="st-me">
        <span class="st-av" aria-hidden="true">{(u().name || '?').trim().charAt(0).toUpperCase()}</span>
        <div style="min-width: 0">
          <div class="ellipsis" style="font-size: 18px; font-weight: 600">{u().name}</div>
          <Show when={since()}><div class="st-lbl">{t('settings.profile.since', { date: since() })}</div></Show>
        </div>
      </div>

      <Show when={stats()}>
        {(s) => (
          <>
            <Show when={!s().history}>{offNote()}</Show>
            <Show when={s().first_day} fallback={<Show when={s().history}><Note title={t('settings.stats.empty.title')} body={t('settings.stats.empty.body')} /></Show>}>
              <Show when={!isNew(s())} fallback={<NewUser s={s()} />}>
                <div class="grp st-grp"><span>{t('settings.stats.group', { period: String(dayDate(s().today).getFullYear()) })}</span><a {...link('/settings/stats')}>{t('settings.stats.seeAll')}</a></div>
                <div class="st-tiles">
                  <SavedTile stats={s()} right={String(dayDate(s().today).getFullYear())} />
                  <Tile label={t('settings.stats.listened')} note={t('settings.stats.perDay', { duration: shortDuration(s().per_day_s) })}><Big parts={bigDuration(s().listened_s)} /></Tile>
                  <Tile label={t('settings.stats.streak')} note={t('settings.stats.longest', { n: s().streak.longest })}><Big parts={[String(s().streak.current), '']} /></Tile>
                  <Tile label={t('settings.stats.finished')} note={s().started ? t('settings.stats.finishRate', { pct: pct(Math.min(100, Math.round((s().finished / s().started) * 100))) }) : undefined}><Big parts={[String(s().finished), '']} /></Tile>
                  <Tile label={t('settings.stats.shows')} note={t('settings.stats.newThisYear', { n: s().shows_new })}><Big parts={[String(s().shows), '']} /></Tile>
                </div>
                <Show when={s().top_shows.length}>
                  <Group>{t('settings.stats.topShows')}</Group>
                  <TopShows shows={s().top_shows} limit={5} />
                </Show>
              </Show>
            </Show>
          </>
        )}
      </Show>

      <div class="box" style="margin-top: 24px">
        <a class="row" {...link('/settings/account')}>{t('settings.profile.account')}<span class="val" /><Chevron /></a>
      </div>
    </Page>
  );
}

/** "Since Thursday", or "Since 24 December" where a weekday would need a case or an article. */
function savedSince(ms: number): string {
  return weekdayAfterSince()
    ? t('settings.stats.savedSince', { day: weekday(ms, 'long') })
    : t('settings.stats.savedSinceDate', { date: date(ms, { day: 'numeric', month: 'long' }) });
}

/** Fewer than 7 days of history: small honest numbers and the calendar explained. */
function NewUser(p: { s: Stats }) {
  const n = () => daysBetween(p.s.first_day, p.s.today);
  return (
    <>
      <div class="grp st-grp"><span>{t('settings.stats.groupDays', { n: n() })}</span><a {...link('/settings/stats')}>{t('settings.stats.seeAll')}</a></div>
      <div class="st-tiles">
        <Tile wide label={t('settings.stats.saved')} right={savedSince(dayDate(p.s.first_day).getTime())}>
          <Big parts={bigDuration(p.s.saved.total_s)} accent size={36} />
          <SavedBar saved={p.s.saved} />
        </Tile>
      </div>
      <div class="st-tiles three" style="margin-top: 10px">
        <Tile label={t('settings.stats.listened')}><Big parts={bigDuration(p.s.listened_s)} size={24} /></Tile>
        <Tile label={t('settings.stats.streakShort')}><Big parts={[String(p.s.streak.current), '']} size={24} /></Tile>
        <Tile label={t('settings.stats.finished')}><Big parts={[String(p.s.finished), '']} size={24} /></Tile>
      </div>
      <div class="st-tile" style="margin-top: 10px">
        <Heatmap year={p.s.calendar.year} days={p.s.calendar.days} today={p.s.today} />
        <div class="st-lbl" style="margin-top: 10px">{t('settings.stats.calendarHint')}</div>
      </div>
    </>
  );
}
