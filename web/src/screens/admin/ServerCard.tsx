// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createSignal } from 'solid-js';
import { post, put } from '../../api';
import { showToast } from '../../state';
import { ago, bytes, cap$, money } from '../../ui/units';
import { failed } from '../settings/parts';
import type { AdminUser } from './Users';
import { t, type PlainKey } from '../../i18n';
import { num } from '../../i18n/fmt';

// Admin › Server (jobs, feeds, storage, version, debug log) and Limits.
// design canvas Admin
export interface JobCount { kind: string; status: string; count: number }
export interface Job { id: number; kind: string; status: string; payload: string; attempts: number; created_at: number; finished_at: number; last_error?: string }
export interface Feed { id: number; title: string; host: string; subscribers: number; episodes: number; last_fetch_at: number; last_ok_at: number; fail_count: number; last_error?: string; uses_podping: boolean }
export interface Storage { database_bytes: number; asset_bytes: number; rendition_bytes: number; renditions: number; episodes: number; transcripts: number; transcript_bytes: number; freed_episodes?: number; freed_bytes?: number }
export interface NativePush { via: 'relay' | 'direct' | 'none'; relay?: { server_id: string; status: string; used_today: number; quota_per_day: number } }
export interface Limits { storage_bytes: number; user_storage_bytes: number; ai_month_micros: number; user_ai_month_micros: number }

// Job kinds as the queue shows them.
const KINDS: Record<string, PlainKey> = {
  transcript: 'admin.server.kind.transcript', transcribe: 'admin.server.kind.transcribe', audio: 'admin.server.kind.audio', chapters: 'admin.server.kind.chapters',
  sponsors: 'admin.server.kind.sponsors', palette: 'admin.server.kind.palette', housekeeping: 'admin.server.kind.housekeeping',
  poll: 'admin.server.kind.poll', fetch: 'admin.server.kind.poll', search: 'admin.server.kind.search', embed: 'admin.server.kind.search',
};
const FAIL = '#C23A22';
const PODPING = 'Podping'; // a protocol name, never translated

function jobWhat(j: Job): string {
  let what = KINDS[j.kind] ? t(KINDS[j.kind]) : j.kind;
  try {
    const p = JSON.parse(j.payload || '{}');
    if (p.episode) what = t('admin.server.job.episode', { what, id: String(p.episode) });
    else if (p.show) what = t('admin.server.job.show', { what, id: String(p.show) });
  } catch { /* not JSON */ }
  // last_error comes from the server, in English.
  return j.status === 'failed' && j.last_error ? t('admin.server.job.failed', { what, error: j.last_error }) : what;
}

export function ServerCard(p: { counts: JobCount[]; jobs: Job[]; feeds: Feed[]; storage: Storage | null; version: string; push?: NativePush | null; users: AdminUser[]; reload: () => void }) {
  const nativePush = () => {
    const n = p.push;
    if (!n) return '';
    if (n.via === 'direct') return t('admin.server.push.direct');
    if (n.via === 'none') return t('admin.server.push.off');
    const r = n.relay;
    if (!r || r.status === 'unregistered') return t('admin.server.push.registering');
    if (r.status === 'blocked') return t('admin.server.push.blocked');
    if (r.status === 'unreachable') return t('admin.server.push.unreachable', { id: r.server_id });
    return t('admin.server.push.relay', { id: r.server_id, used: num(r.used_today), quota: num(r.quota_per_day) });
  };
  const [allFeeds, setAllFeeds] = createSignal(false);
  const [debugUser, setDebugUser] = createSignal('');
  const count = (s: string) => p.counts.filter((c) => c.status === s).reduce((n, c) => n + c.count, 0);
  const stats = () => [
    { value: count('running'), label: t('admin.server.stat.running'), fg: 'var(--ink)' },
    { value: count('queued'), label: t('admin.server.stat.waiting'), fg: 'var(--ink)' },
    { value: count('failed'), label: t('admin.server.stat.failed'), fg: count('failed') ? FAIL : 'var(--ink)' },
  ];
  const failing = () => p.feeds.filter((f) => f.fail_count > 0);
  const lastPoll = () => Math.max(0, ...p.feeds.map((f) => f.last_fetch_at));
  const feeds = () => (allFeeds() ? p.feeds : failing());
  const cache = () => (p.storage ? p.storage.rendition_bytes + p.storage.asset_bytes : 0);

  const retry = async (j: Job) => {
    try { await post(`/api/admin/jobs/${j.id}/retry`); showToast({ text: t('admin.server.toast.retrying') }); p.reload(); } catch (e) { failed(e); }
  };
  const fetchNow = async (f: Feed) => {
    try { await post(`/api/admin/feeds/${f.id}/fetch`); showToast({ text: t('admin.server.toast.fetching', { title: f.title }) }); setTimeout(p.reload, 3000); } catch (e) { failed(e); }
  };
  const debugHref = () => '/api/admin/debug/events?since=24h&download=1' + (debugUser() ? '&user=' + debugUser() : '');

  return (
    <section class="card" id="server">
      <h2 class="h2" style="margin-bottom: 14px">{t('admin.server.title')}</h2>
      <div class="stats" style="display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px">
        <For each={stats()} keyed={false}>
          {(s) => (
            <div style="background: var(--soft); border-radius: 18px; padding: 14px">
              <div style={{ 'font-size': '26px', 'font-weight': 600, 'font-variant-numeric': 'tabular-nums', color: s().fg }}>{s().value}</div>
              <div style="font-size: 13px; color: var(--sub); margin-top: 2px">{s().label}</div>
            </div>
          )}
        </For>
      </div>
      <div style="margin-top: 16px">
        <For each={p.jobs.slice(0, 8)}>
          {(j) => (
            <div style="display: flex; align-items: center; gap: 10px; padding: 10px 0; border-top: 1px solid var(--line); font-size: 14px; min-height: 44px">
              <span style="flex: 1; min-width: 0; white-space: nowrap; overflow: hidden; text-overflow: ellipsis" title={jobWhat(j)}>{jobWhat(j)}</span>
              <Show when={j.status === 'failed'} fallback={<span style={{ color: j.status === 'running' ? 'var(--accent-text)' : 'var(--sub)', 'font-weight': 600 }}>{j.status === 'running' ? t('admin.server.job.running') : t('admin.server.job.waiting')}</span>}>
                <button onClick={() => retry(j)} aria-label={t('admin.server.a11y.retry', { job: jobWhat(j) })} style={{ border: 0, background: 'none', padding: '10px 0', margin: '-10px 0', height: '44px', font: 'inherit', 'font-size': '14px', color: FAIL, 'font-weight': 600, cursor: 'pointer' }}>{t('admin.server.job.retry')}</button>
              </Show>
            </div>
          )}
        </For>
        <Show when={p.jobs.length > 8}><div style="font-size: 13px; color: var(--faint); padding: 4px 0">{t('admin.server.jobs.more', { n: p.jobs.length - 8 })}</div></Show>
      </div>

      <div class="sub" style="display: flex; align-items: center; justify-content: space-between; text-transform: none; letter-spacing: 0; font-size: 13px; font-weight: 600; color: var(--sub)">
        <span>{t('admin.server.feeds', { n: p.feeds.length, failing: failing().length, when: ago(lastPoll(), undefined, true) })}</span>
        <button class="btn" style="height: 30px; font-size: 13px; background: transparent; color: var(--accent-text); padding: 0 6px" onClick={() => setAllFeeds(!allFeeds())}>{allFeeds() ? t('admin.server.feeds.failingOnly') : t('admin.server.feeds.all')}</button>
      </div>
      <For each={feeds()}>
        {(f) => (
          <div style="display: flex; align-items: center; gap: 10px; padding: 8px 0; border-top: 1px solid var(--line); font-size: 14px">
            <div style="flex: 1; min-width: 0">
              <div class="ellipsis" style="font-weight: 600">{f.title || f.host}</div>
              <div class="ellipsis" style={{ 'font-size': '12px', color: f.fail_count ? FAIL : 'var(--faint)' }}>
                {f.fail_count ? t('admin.server.feed.failing', { error: f.last_error || t('admin.server.feed.failingDefault'), n: f.fail_count }) : t('admin.server.feed.polled', { host: f.host, when: ago(f.last_fetch_at, undefined, true) }) + (f.uses_podping ? ' · ' + PODPING : '')}
              </div>
            </div>
            <button class="btn" style="height: 32px; font-size: 13px" onClick={() => fetchNow(f)}>{t('admin.server.feed.fetch')}</button>
          </div>
        )}
      </For>

      <div class="sub">{t('admin.server.debug')}</div>
      <div style="display: flex; flex-wrap: wrap; align-items: center; gap: 8px">
        <select class="field" aria-label={t('admin.server.debug.user')} value={debugUser()} onChange={(e) => setDebugUser(e.currentTarget.value)} style="flex: 1; min-width: 140px; cursor: pointer">
          <option value="">{t('admin.server.debug.everyone')}</option>
          <For each={p.users}>{(u) => <option value={String(u.id)}>{u.name}</option>}</For>
        </select>
        <a class="btn" href={debugHref()} download="phon-debug.jsonl" style="display: inline-flex; align-items: center; text-decoration: none">{t('admin.server.debug.download')}</a>
      </div>

      <div style="display: flex; justify-content: space-between; align-items: center; gap: 10px; margin-top: 14px; font-size: 13px; color: var(--faint)">
        <span>{t('admin.server.cache', { size: bytes(cache()) })}{p.storage?.freed_bytes ? ' · ' + t('admin.server.freed', { size: bytes(p.storage.freed_bytes), n: p.storage.freed_episodes ?? 0 }) : ''}{p.version ? ' · ' + t('admin.server.version', { version: p.version }) : ''}{nativePush() ? ' · ' + nativePush() : ''}</span>
        <button class="btn" disabled title={t('admin.server.prune.hint')}>{t('admin.server.prune')}</button>
      </div>
    </section>
  );
}

function Cap(p: { name: string; value: number; unit: 'bytes' | 'micros'; onSave: (v: number) => void }) {
  const [edit, setEdit] = createSignal(false);
  const [text, setText] = createSignal('');
  const label = () => (p.value ? (p.unit === 'bytes' ? bytes(p.value) : cap$(p.value)) : t('admin.limits.none'));
  const start = () => { setText(p.value ? String(p.unit === 'bytes' ? +(p.value / 1e9).toFixed(1) : +(p.value / 1e6).toFixed(2)) : ''); setEdit(true); };
  const save = () => {
    if (!edit()) return;
    setEdit(false);
    const raw = text().trim();
    const n = raw === '' ? 0 : Number(raw);
    if (!Number.isFinite(n) || n < 0) return;
    const v = Math.round(n * (p.unit === 'bytes' ? 1e9 : 1e6));
    if (v !== p.value) p.onSave(v);
  };
  return (
    <Show when={edit()} fallback={
      <button aria-label={t('admin.limits.a11y.change', { name: p.name })} onClick={start} style="border: 0; background: var(--soft); border-radius: 8px; padding: 2px 8px; font: inherit; font-weight: 600; color: var(--ink); cursor: pointer">{label()}</button>}>
      <input class="field" inputmode="decimal" aria-label={p.unit === 'bytes' ? t('admin.limits.a11y.gb', { name: p.name }) : t('admin.limits.a11y.dollars', { name: p.name })} placeholder={p.unit === 'bytes' ? t('admin.unit.gb') : '$'} value={text()}
        ref={(el) => queueMicrotask(() => el.focus())} onInput={(e) => setText(e.currentTarget.value)} onBlur={save}
        onKeyDown={(e) => { if (e.key === 'Enter') save(); if (e.key === 'Escape') setEdit(false); }}
        style="width: 90px; height: 28px; font-weight: 600" />
    </Show>
  );
}

export function LimitsCard(p: { limits: Limits; setLimits: (l: Limits) => void; storage: Storage | null; spend: number }) {
  const set = async (k: keyof Limits, v: number) => {
    try { p.setLimits(await put<Limits>('/api/admin/limits', { ...p.limits, [k]: v })); } catch (e) { failed(e); }
  };
  const audio = () => (p.storage ? p.storage.rendition_bytes + p.storage.asset_bytes : 0);
  const share = (used: number | null, cap: number) => (cap > 0 && used !== null ? Math.min(100, Math.round((used / cap) * 100)) + '%' : '0%');
  const rows = () => [
    { key: 'storage_bytes' as const, name: t('admin.limits.storage'), used: bytes(audio()), raw: audio(), unit: 'bytes' as const, when: t('admin.limits.storage.when') },
    { key: 'user_storage_bytes' as const, name: t('admin.limits.userStorage'), used: t('admin.limits.upTo'), raw: null, unit: 'bytes' as const, when: t('admin.limits.userStorage.when') },
    { key: 'ai_month_micros' as const, name: t('admin.limits.ai'), used: money(p.spend), raw: p.spend, unit: 'micros' as const, when: t('admin.limits.ai.when') },
    { key: 'user_ai_month_micros' as const, name: t('admin.limits.userAi'), used: t('admin.limits.upTo'), raw: null, unit: 'micros' as const, when: t('admin.limits.userAi.when') },
  ];
  return (
    <section class="card" id="limits">
      <h2 class="h2" style="margin-bottom: 4px">{t('admin.limits.title')}</h2>
      <For each={rows()} keyed={false}>
        {(l, i) => (
          <div style={{ padding: '14px 0', 'border-top': i ? '1px solid var(--line)' : '0' }}>
            <div style="display: flex; align-items: baseline; gap: 10px; flex-wrap: wrap">
              <span style="font-size: 15px; font-weight: 600; flex: 1">{l().name}</span>
              <span style="font-size: 14px; color: var(--sub); font-variant-numeric: tabular-nums">{l().used} {t('admin.limits.of')} <Cap name={l().name} value={p.limits[l().key]} unit={l().unit} onSave={(v) => set(l().key, v)} /></span>
            </div>
            <div style="height: 6px; border-radius: 3px; background: var(--soft); margin-top: 10px"><div style={{ height: '6px', 'border-radius': '3px', width: share(l().raw, p.limits[l().key]), background: 'var(--accent-line)' }} /></div>
            <div style="font-size: 12px; color: var(--faint); margin-top: 6px">{l().when}</div>
          </div>
        )}
      </For>
    </section>
  );
}
