// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createSignal, onSettled } from 'solid-js';
import { del, get, post } from '../../api';
import { showToast } from '../../state';
import { ago } from '../../ui/units';
import { failed } from '../settings/parts';
import type { AdminUser } from './Users';
import { t, type PlainKey } from '../../i18n';
import { date } from '../../i18n/fmt';

// Admin › Access codes: the narrow, revocable way in for an account that
// cannot use a passkey (App Review). A code is shown once, at creation.
interface AccessCode {
  id: number; user_id: number | null; account_name: string; label: string; created_at: string;
  expires_at: string | null; revoked_at: string | null; last_used_at: string | null; last_used_ua: string; uses: number;
  status: 'active' | 'pending' | 'expired' | 'revoked';
}

const NEW = 'new';
const STATUS: Record<AccessCode['status'], PlainKey> = { active: 'admin.codes.status.active', pending: 'admin.codes.status.pending', expired: 'admin.codes.status.expired', revoked: 'admin.codes.status.revoked' };
const when = (iso: string | null) => (iso ? ago(Date.parse(iso)) : t('time.never'));
const until = (iso: string | null) => (iso ? date(Date.parse(iso), { day: 'numeric', month: 'short', year: 'numeric' }) : t('time.never'));

export function AccessCodesCard(p: { users: AdminUser[]; reloadUsers: () => void }) {
  const [codes, setCodes] = createSignal<AccessCode[]>([]);
  const [creating, setCreating] = createSignal(false);
  const [account, setAccount] = createSignal('');
  const [newName, setNewName] = createSignal('');
  const [label, setLabel] = createSignal('');
  const [days, setDays] = createSignal('0');
  const [shown, setShown] = createSignal('');
  const [revoking, setRevoking] = createSignal<number | null>(null);
  const [busy, setBusy] = createSignal(false);

  const load = () => get<{ access_codes: AccessCode[] }>('/api/auth/access-codes').then((r) => setCodes(r.access_codes), () => {});
  onSettled(() => { void load(); });

  const ready = () => (account() === NEW ? !!newName().trim() : !!account());
  const create = async () => {
    setBusy(true);
    try {
      const body = account() === NEW ? { name: newName().trim() } : { user_id: Number(account()) };
      const r = await post<{ code: string }>('/api/auth/access-codes', { ...body, label: label().trim(), expires_in_days: Number(days()) });
      setShown(r.code);
      setCreating(false); setAccount(''); setNewName(''); setLabel(''); setDays('0');
      load();
    } catch (e) { failed(e); } finally { setBusy(false); }
  };
  const copy = async () => {
    try { await navigator.clipboard.writeText(shown()); showToast({ text: t('admin.toast.codeCopied') }); } catch { showToast({ text: t('admin.toast.copyFailed') }); }
  };
  const revoke = async (c: AccessCode) => {
    if (revoking() !== c.id) { setRevoking(c.id); return; }
    try { await del(`/api/auth/access-codes/${c.id}`); setRevoking(null); load(); } catch (e) { failed(e); }
  };
  const demo = async () => {
    setBusy(true);
    try {
      await post('/api/admin/appreview');
      showToast({ text: t('admin.codes.toast.appReview') });
      p.reloadUsers();
    } catch (e) { failed(e); } finally { setBusy(false); }
  };

  return (
    <section class="card" id="access-codes" style="grid-column: 1 / 3">
      <div style="display: flex; flex-wrap: wrap; gap: 8px; align-items: center; justify-content: space-between; margin-bottom: 14px">
        <h2 class="h2">{t('admin.codes.title')}</h2>
        <span style="display: inline-flex; gap: 8px">
          <button class="btn" disabled={busy()} onClick={demo} title={t('admin.codes.appReview.hint')}>{t('admin.codes.appReview')}</button>
          <button class="btn acc" style="background: var(--accent); color: var(--on-accent)" onClick={() => { setCreating(!creating()); setShown(''); }}>{t('admin.codes.new')}</button>
        </span>
      </div>

      <Show when={creating()}>
        <form style="display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-bottom: 14px" onSubmit={(e) => { e.preventDefault(); if (ready()) create(); }}>
          <select class="field" aria-label={t('admin.codes.account')} value={account()} onChange={(e) => setAccount(e.currentTarget.value)}>
            <option value="" disabled>{t('admin.codes.account')}</option>
            <For each={p.users}>{(u) => <option value={String(u.id)}>{u.name}</option>}</For>
            <option value={NEW}>{t('admin.codes.newAccount')}</option>
          </select>
          <Show when={account() === NEW}>
            <input class="field" aria-label={t('admin.codes.a11y.newAccountName')} placeholder={t('admin.codes.accountName')} maxlength="64" style="width: 150px" value={newName()} onInput={(e) => setNewName(e.currentTarget.value)} />
          </Show>
          <input class="field" aria-label={t('admin.codes.label')} placeholder={t('admin.codes.labelHint')} maxlength="80" style="width: 170px" value={label()} onInput={(e) => setLabel(e.currentTarget.value)} />
          <select class="field" aria-label={t('admin.codes.expires')} value={days()} onChange={(e) => setDays(e.currentTarget.value)}>
            <option value="0">{t('admin.codes.expires.never')}</option>
            <option value="7">{t('admin.codes.expires.in', { n: 7 })}</option>
            <option value="30">{t('admin.codes.expires.in', { n: 30 })}</option>
            <option value="90">{t('admin.codes.expires.in', { n: 90 })}</option>
          </select>
          <button class="btn acc" type="submit" disabled={busy() || !ready()} style="background: var(--accent); color: var(--on-accent)">{t('admin.codes.create')}</button>
          <button class="btn" type="button" style="background: transparent; color: var(--sub)" onClick={() => setCreating(false)}>{t('common.cancel')}</button>
        </form>
      </Show>

      <Show when={shown()}>
        <div style="display: flex; gap: 8px; align-items: center; margin-bottom: 14px">
          <input class="field" readonly aria-label={t('admin.codes.a11y.shown')} value={shown()} onFocus={(e) => e.currentTarget.select()} style="flex: 1; font-family: ui-monospace, Menlo, monospace; font-size: 13px" />
          <button class="btn" onClick={copy}>{t('common.copy')}</button>
          <button class="btn" aria-label={t('admin.codes.a11y.hide')} style="background: transparent; color: var(--sub)" onClick={() => setShown('')}>{t('common.done')}</button>
        </div>
      </Show>

      <Show when={codes().length} fallback={<div style="font-size: 14px; color: var(--sub)">{t('admin.codes.empty')}</div>}>
        <div style="overflow-x: auto">
          <table style="width: 100%; border-collapse: collapse; min-width: 560px">
            <thead><tr><th class="th">{t('admin.codes.account')}</th><th class="th">{t('admin.codes.label')}</th><th class="th">{t('admin.codes.col.status')}</th><th class="th">{t('admin.codes.col.lastUsed')}</th><th class="th">{t('admin.codes.expires')}</th><th class="th" /></tr></thead>
            <tbody>
              <For each={codes()}>
                {(c) => (
                  <tr>
                    <td class="td" style="font-weight: 600">{c.account_name}</td>
                    <td class="td" style="color: var(--sub)">{c.label || '—'}</td>
                    <td class="td" style="color: var(--sub)">{STATUS[c.status] ? t(STATUS[c.status]) : c.status}</td>
                    <td class="td" style="color: var(--sub)" title={c.last_used_ua || undefined}>{when(c.last_used_at)}{c.uses > 1 ? ' · ' + t('admin.codes.uses', { n: c.uses }) : ''}</td>
                    <td class="td" style="color: var(--sub)">{until(c.expires_at)}</td>
                    <td class="td" style="text-align: right">
                      <Show when={c.status === 'active' || c.status === 'pending'}>
                        <button class="btn" style="background: transparent; color: #C23A22" onClick={() => revoke(c)} onBlur={() => revoking() === c.id && setRevoking(null)}>
                          {revoking() === c.id ? t('admin.codes.revokeConfirm') : t('admin.codes.revoke')}
                        </button>
                      </Show>
                    </td>
                  </tr>
                )}
              </For>
            </tbody>
          </table>
        </div>
      </Show>
    </section>
  );
}
