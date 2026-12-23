// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createSignal, onSettled } from 'solid-js';
import { get } from '../api';
import { me } from '../state';
import { link, route } from '../router';
import type { AiState } from '../ui/ai';
import { UsersCard, type AdminUser } from './admin/Users';
import { AiPage } from './admin/AiPage';
import { KeysPage } from './admin/KeysPage';
import { AccessCodesCard } from './admin/AccessCodes';
import { ServerCard, LimitsCard, type Feed, type Job, type JobCount, type Limits, type Storage, type NativePush } from './admin/ServerCard';
import './admin/admin.css';
import { t, type PlainKey } from '../i18n';

// /admin: users, AI providers, server. Admins only; everyone else gets an
// empty page and no admin request is made. design canvas Admin
const NAV: { id: string; label: PlainKey; d: string }[] = [
  { id: 'users', label: 'admin.nav.users', d: 'M9 11a4 4 0 1 0 0-8a4 4 0 0 0 0 8zM2.5 20.5c.9-3.4 3.4-5.5 6.5-5.5s5.6 2.1 6.5 5.5M16 4a4 4 0 0 1 0 7M18.5 15c1.8.8 3 2.6 3.5 5.5' },
  { id: 'ai', label: 'admin.nav.ai', d: 'M12 3l1.9 5.1L19 10l-5.1 1.9L12 17l-1.9-5.1L5 10l5.1-1.9zM19 16l.8 2.2L22 19l-2.2.8L19 22l-.8-2.2L16 19l2.2-.8z' },
  { id: 'server', label: 'admin.nav.server', d: 'M4 5h16v5H4zM4 14h16v5H4zM8 7.5h.01M8 16.5h.01' },
];

export function Admin() {
  return (
    <Show when={me()?.is_admin} fallback={<div style="min-height: 100%; background: var(--bg)" />}>
      <AdminPage />
    </Show>
  );
}

function AdminPage() {
  const [users, setUsers] = createSignal<AdminUser[]>([]);
  const [ai, setAi] = createSignal<AiState | null>(null);
  const [jobs, setJobs] = createSignal<{ counts: JobCount[]; jobs: Job[] }>({ counts: [], jobs: [] });
  const [feeds, setFeeds] = createSignal<Feed[]>([]);
  const [storage, setStorage] = createSignal<Storage | null>(null);
  const [limits, setLimits] = createSignal<Limits | null>(null);
  const [version, setVersion] = createSignal('');
  const [push, setPush] = createSignal<NativePush | null>(null);
  const section = () => (route().split('?')[0].split('/')[2] || 'users');
  // /admin/ai and /admin/ai/keys are pages of their own; Users and Server share one scrolling page.
  const page = () => (section() !== 'ai' ? 'main' : route().split('?')[0].split('/')[3] === 'keys' ? 'keys' : 'ai');

  const quiet = <T,>(p: Promise<T>, set: (v: T) => void) => p.then(set, () => {});
  const loadUsers = () => quiet(get<AdminUser[]>('/api/admin/users'), setUsers);
  const loadServer = () => Promise.all([
    quiet(get<{ counts: JobCount[]; jobs: Job[] }>('/api/admin/jobs'), setJobs),
    quiet(get<Feed[]>('/api/admin/feeds'), setFeeds),
    quiet(get<Storage>('/api/admin/storage'), setStorage),
    quiet(get<NativePush>('/api/admin/push'), setPush),
  ]);
  onSettled(() => {
    loadUsers();
    loadServer();
    quiet(get<AiState>('/api/admin/ai'), setAi);
    quiet(get<Limits>('/api/admin/limits'), setLimits);
    fetch('/healthz').then((r) => r.text()).then((t) => { const m = /^ok\s+(\S+)/.exec(t.trim()); if (m) setVersion(m[1]); }, () => {});
    const s = section();
    if (s !== 'users' && s !== 'ai') requestAnimationFrame(() => document.getElementById(s)?.scrollIntoView());
  });
  const go = (id: string) => (e: MouseEvent) => {
    const from = page();
    link(id === 'users' ? '/admin' : '/admin/' + id).onClick(e);
    if (!e.defaultPrevented || id === 'ai' || from !== 'main') return;
    const el = document.getElementById(id);
    if (id === 'users') document.querySelector('.page')?.scrollTo({ top: 0, behavior: 'smooth' }); else el?.scrollIntoView({ behavior: 'smooth' });
  };
  const spend = () => (ai()?.usage ?? []).reduce((n, u) => n + u.cost_micros, 0);

  return (
    <div class="admin">
      <aside>
        <div class="brand" style="display: flex; align-items: center; gap: 10px; padding: 0 12px 22px">
          <span class="phon-mark" aria-hidden="true" style="width: 30px; height: 30px" />
          <span class="serif" style="font-size: 26px; font-weight: 600">Phon</span>
          <span style="font-size: 13px; font-weight: 600; color: var(--faint)">{t('admin.brand')}</span>
        </div>
        <For each={NAV}>
          {(n) => {
            const cur = () => section() === n.id;
            const href = n.id === 'users' ? '/admin' : '/admin/' + n.id;
            return (
              <a class="nav" href={href} onClick={go(n.id)} aria-current={cur() ? 'page' : 'false'}
                style={{ background: cur() ? 'var(--card)' : 'transparent', color: 'var(--ink)', 'box-shadow': cur() ? '0 1px 3px rgba(23,21,26,0.06)' : 'none' }}>
                <span style={{ display: 'flex', color: cur() ? 'var(--accent-line)' : 'var(--icon)' }}>
                  <svg style="width: 22px; height: 22px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d={n.d} /></svg>
                </span>{t(n.label)}
              </a>
            );
          }}
        </For>
        <a class="nav backlink" {...link('/')} style="margin-top: auto; color: var(--sub)">
          <svg style="width: 22px; height: 22px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 5l-7 7 7 7" /></svg>{t('admin.nav.back')}
        </a>
      </aside>
      <Show when={page() === 'main'}>
        <main>
          <UsersCard users={users()} setUsers={setUsers} reload={loadUsers} />
          <ServerCard counts={jobs().counts} jobs={jobs().jobs} feeds={feeds()} storage={storage()} version={version()} push={push()} users={users()} reload={loadServer} />
          <Show when={limits()}>
            <LimitsCard limits={limits()!} setLimits={setLimits} storage={storage()} spend={spend()} />
          </Show>
          <AccessCodesCard users={users()} reloadUsers={loadUsers} />
        </main>
      </Show>
      <Show when={page() === 'ai'}>
        <main class="ai">
          <Show when={ai()} fallback={<section class="card" style="grid-column: 1 / -1"><h2 class="h2">{t('admin.ai.month')}</h2></section>}>
            <AiPage ai={ai()!} setAi={setAi} limits={limits()} setLimits={setLimits} />
          </Show>
        </main>
      </Show>
      <Show when={page() === 'keys'}>
        <main class="keys">
          <Show when={ai()}>
            <KeysPage ai={ai()!} setAi={setAi} limits={limits()} setLimits={setLimits} />
          </Show>
        </main>
      </Show>
    </div>
  );
}
