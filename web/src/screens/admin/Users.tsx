// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createSignal } from 'solid-js';
import { ApiError, del, patch, post, put } from '../../api';
import { me, showToast } from '../../state';
import { ACCENTS } from '../../theme';
import { ago } from '../../ui/units';
import { failed } from '../settings/parts';
import { t } from '../../i18n';

// Admin › Users. design canvas Admin
export interface AdminUser { id: number; name: string; is_admin: boolean; created_at: number; last_seen_at: number; subscriptions: number; passkeys: number; native_devices?: number; ai_covered?: boolean; ai_trusted?: boolean }

const initial = (n: string) => (n || '?').trim().charAt(0).toUpperCase();

/** Per-user caps: -1 = server default, 0 = none. Shown in GB and dollars. */
function LimitsForm(p: { user: AdminUser; onDone: () => void }) {
  const [storage, setStorage] = createSignal('');
  const [spend, setSpend] = createSignal('');
  const parse = (v: string, unit: number) => (v.trim() === '' ? -1 : Math.max(0, Math.round(Number(v) * unit)));
  const ok = () => [storage(), spend()].every((v) => v.trim() === '' || (Number.isFinite(Number(v)) && Number(v) >= 0));
  const save = async () => {
    try {
      await put(`/api/admin/users/${p.user.id}/limits`, { storage_bytes: parse(storage(), 1e9), ai_month_micros: parse(spend(), 1e6) });
      showToast({ text: t('admin.users.toast.limitsSaved') });
      p.onDone();
    } catch (e) { failed(e); }
  };
  return (
    <form style="display: flex; flex-wrap: wrap; align-items: center; gap: 8px" onSubmit={(e) => { e.preventDefault(); if (ok()) save(); }}>
      <label style="display: flex; align-items: center; gap: 6px; font-size: 13px; color: var(--sub)">{t('admin.users.limits.storage')}
        <input class="field" inputmode="decimal" placeholder={t('admin.users.limits.default')} aria-label={t('admin.users.limits.a11y.storage', { name: p.user.name })} style="width: 130px" value={storage()} onInput={(e) => setStorage(e.currentTarget.value)} /> {t('admin.unit.gb')}
      </label>
      <label style="display: flex; align-items: center; gap: 6px; font-size: 13px; color: var(--sub)">{t('admin.users.limits.spend')}
        <input class="field" inputmode="decimal" placeholder={t('admin.users.limits.default')} aria-label={t('admin.users.limits.a11y.spend', { name: p.user.name })} style="width: 130px" value={spend()} onInput={(e) => setSpend(e.currentTarget.value)} /> {t('admin.users.limits.perMonth')}
      </label>
      <button class="btn acc" type="submit" disabled={!ok()} style="background: var(--accent); color: var(--on-accent)">{t('common.save')}</button>
      <button class="btn" type="button" style="background: transparent; color: var(--sub)" onClick={p.onDone}>{t('common.cancel')}</button>
    </form>
  );
}

export function UsersCard(p: { users: AdminUser[]; setUsers: (u: AdminUser[]) => void; reload: () => void }) {
  const [invite, setInvite] = createSignal('');
  const [recovery, setRecovery] = createSignal<{ name: string; code: string } | null>(null);
  const newRecovery = async (u: AdminUser) => {
    if (!confirm(t('admin.users.confirm.recovery', { name: u.name }))) return;
    try {
      const r = await post<{ code: string }>('/api/auth/recovery-codes', { user_id: u.id });
      setRecovery({ name: u.name, code: r.code });
    } catch (e) { failed(e); }
  };
  const [open, setOpen] = createSignal<number | null>(null);
  const colour = (u: AdminUser, i: number) => (u.id === me()?.id ? 'var(--accent)' : ACCENTS[(i + 1) % ACCENTS.length]);

  const newInvite = async () => {
    try {
      const r = await post<{ code: string }>('/api/auth/invites');
      setInvite(`${location.origin}/signin?invite=${encodeURIComponent(r.code)}`);
    } catch (e) { failed(e); }
  };
  const copy = async () => {
    try { await navigator.clipboard.writeText(invite()); showToast({ text: t('admin.toast.linkCopied') }); } catch { showToast({ text: t('admin.toast.copyFailed') }); }
  };
  const flip = async (u: AdminUser) => {
    try { p.setUsers(await patch<AdminUser[]>(`/api/admin/users/${u.id}`, { is_admin: !u.is_admin })); } catch (e) {
      if (e instanceof ApiError && e.status === 409) showToast({ text: t('admin.users.toast.lastAdmin') }); else failed(e);
    }
  };
  const remove = async (u: AdminUser) => {
    if (!confirm(t('admin.users.confirm.remove', { name: u.name }))) return;
    try { await del(`/api/admin/users/${u.id}`); setOpen(null); p.reload(); } catch (e) {
      if (e instanceof ApiError && e.status === 409) showToast({ text: t('admin.users.toast.lastAdmin') }); else failed(e);
    }
  };

  const Avatar = (q: { u: AdminUser; i: number }) => (
    <span style={{ width: '30px', height: '30px', 'border-radius': '15px', background: colour(q.u, q.i), color: '#FFFFFF', 'font-size': '13px', 'font-weight': 700, display: 'flex', 'align-items': 'center', 'justify-content': 'center', 'flex-shrink': 0 }}>{initial(q.u.name)}</span>
  );
  const Role = (q: { u: AdminUser }) => (
    <button onClick={() => flip(q.u)} aria-label={t('admin.users.a11y.role', { name: q.u.name })}
      style={{ height: '30px', padding: '0 12px', 'border-radius': '15px', border: 0, font: 'inherit', 'font-size': '13px', 'font-weight': 600, cursor: 'pointer',
        background: q.u.is_admin ? 'var(--tint)' : 'var(--soft)', color: q.u.is_admin ? 'var(--accent-text)' : 'var(--sub)' }}>{q.u.is_admin ? t('admin.users.role.admin') : t('admin.users.role.normal')}</button>
  );
  const Actions = (q: { u: AdminUser }) => (
    <span style="display: inline-flex; gap: 4px; justify-content: flex-end">
      <button class="btn" onClick={() => newRecovery(q.u)} aria-label={t('admin.users.a11y.recovery', { name: q.u.name })} style="background: transparent; color: var(--sub)">{t('admin.users.recovery')}</button>
      <button class="btn" aria-expanded={open() === q.u.id ? 'true' : 'false'} aria-label={t('admin.users.a11y.more', { name: q.u.name })} style="background: transparent; color: var(--sub); padding: 0 10px"
        onClick={() => setOpen(open() === q.u.id ? null : q.u.id)}>
        <svg style="width: 18px; height: 18px; display: block" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><circle cx="5" cy="12" r="1.9" /><circle cx="12" cy="12" r="1.9" /><circle cx="19" cy="12" r="1.9" /></svg>
      </button>
    </span>
  );
  const Details = (q: { u: AdminUser }) => (
    <div style="display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px; padding: 4px 0 12px">
      <LimitsForm user={q.u} onDone={() => setOpen(null)} />
      <Show when={q.u.id !== me()?.id}>
        <button class="btn" style="background: transparent; color: #C23A22" onClick={() => remove(q.u)}>{t('admin.users.remove')}</button>
      </Show>
    </div>
  );
  const keys = (n: number) => String(n);
  const seen = (u: AdminUser) => ago(u.last_seen_at);

  return (
    <section class="card" id="users" style="grid-column: 1 / 3">
      <div style="display: flex; align-items: center; justify-content: space-between; margin-bottom: 14px">
        <h2 class="h2">{t('admin.users.title')}</h2>
        <button class="btn acc" style="background: var(--accent); color: var(--on-accent)" onClick={newInvite}>{t('admin.users.invite')}</button>
      </div>
      <Show when={invite()}>
        <div style="display: flex; gap: 8px; align-items: center; margin-bottom: 14px">
          <input class="field" readonly aria-label={t('admin.users.a11y.inviteLink')} value={invite()} onFocus={(e) => e.currentTarget.select()} style="flex: 1; font-family: ui-monospace, Menlo, monospace; font-size: 13px" />
          <button class="btn" onClick={copy}>{t('common.copy')}</button>
          <button class="btn" aria-label={t('admin.users.a11y.hideInvite')} style="background: transparent; color: var(--sub)" onClick={() => setInvite('')}>{t('common.done')}</button>
        </div>
      </Show>
      <Show when={recovery()}>
        {(r) => (
          <div style="display: flex; gap: 8px; align-items: center; margin-bottom: 14px; flex-wrap: wrap">
            <span style="color: var(--sub); font-size: 14px">{t('admin.users.recoveryShown', { name: r().name })}</span>
            <input class="field" readonly aria-label={t('admin.users.a11y.recoveryCode')} value={r().code} onFocus={(e) => e.currentTarget.select()} style="width: 160px; font-family: ui-monospace, Menlo, monospace; font-size: 15px; letter-spacing: 1px" />
            <button class="btn" onClick={async () => { try { await navigator.clipboard.writeText(r().code); showToast({ text: t('admin.toast.codeCopied') }); } catch { showToast({ text: t('admin.toast.copyFailed') }); } }}>{t('common.copy')}</button>
            <button class="btn" aria-label={t('admin.users.a11y.hideRecovery')} style="background: transparent; color: var(--sub)" onClick={() => setRecovery(null)}>{t('common.done')}</button>
          </div>
        )}
      </Show>
      <table class="users-wide" style="width: 100%; border-collapse: collapse">
        <thead><tr><th class="th">{t('admin.users.col.name')}</th><th class="th">{t('admin.users.col.role')}</th><th class="th">{t('admin.users.col.passkeys')}</th><th class="th">{t('admin.users.col.seen')}</th><th class="th">{t('admin.users.col.storage')}</th><th class="th" /></tr></thead>
        <tbody>
          <For each={p.users}>
            {(u, i) => (
              <>
                <tr>
                  <td class="td"><span style="display: flex; align-items: center; gap: 10px"><Avatar u={u} i={i()} /><span style="font-weight: 600">{u.name}</span></span></td>
                  <td class="td"><Role u={u} /></td>
                  <td class="td" style="color: var(--sub)">{keys(u.passkeys)}{u.native_devices ? ' · ' + t('admin.users.apps', { n: u.native_devices }) : ''}</td>
                  <td class="td" style="color: var(--sub)">{seen(u)}</td>
                  <td class="td" style="color: var(--sub); font-variant-numeric: tabular-nums">—</td>
                  <td class="td" style="text-align: right"><Actions u={u} /></td>
                </tr>
                <Show when={open() === u.id}>
                  <tr><td colspan="6"><Details u={u} /></td></tr>
                </Show>
              </>
            )}
          </For>
        </tbody>
      </table>
      <div class="users-narrow">
        <For each={p.users}>
          {(u, i) => (
            <div style="border-top: 1px solid var(--line); padding: 12px 0">
              <div style="display: flex; align-items: center; gap: 10px">
                <Avatar u={u} i={i()} />
                <div style="flex: 1; min-width: 0">
                  <div class="ellipsis" style="font-weight: 600; font-size: 15px">{u.name}</div>
                  <div style="font-size: 13px; color: var(--sub)">{t('admin.users.passkeys', { n: u.passkeys })}{u.native_devices ? ' · ' + t('admin.users.apps', { n: u.native_devices }) : ''} · {seen(u)}</div>
                </div>
                <Role u={u} />
              </div>
              <div style="display: flex; justify-content: flex-end; margin-top: 6px"><Actions u={u} /></div>
              <Show when={open() === u.id}><Details u={u} /></Show>
            </div>
          )}
        </For>
      </div>
    </section>
  );
}
