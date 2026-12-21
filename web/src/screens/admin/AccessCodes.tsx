// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createSignal, onSettled } from 'solid-js';
import { del, get, post } from '../../api';
import { showToast } from '../../state';
import { ago } from '../../ui/units';
import { failed } from '../settings/parts';
import type { AdminUser } from './Users';

// Admin › Access codes: the narrow, revocable way in for an account that
// cannot use a passkey (App Review). A code is shown once, at creation.
interface AccessCode {
  id: number; user_id: number | null; account_name: string; label: string; created_at: string;
  expires_at: string | null; revoked_at: string | null; last_used_at: string | null; last_used_ua: string; uses: number;
  status: 'active' | 'pending' | 'expired' | 'revoked';
}

const NEW = 'new';
const STATUS: Record<AccessCode['status'], string> = { active: 'Active', pending: 'Not used yet', expired: 'Expired', revoked: 'Revoked' };
const when = (iso: string | null) => (iso ? ago(Date.parse(iso)) : 'Never');
const until = (iso: string | null) => (iso ? new Date(iso).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' }) : 'Never');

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
    try { await navigator.clipboard.writeText(shown()); showToast({ text: 'Code copied' }); } catch { showToast({ text: 'Copy did not work' }); }
  };
  const revoke = async (c: AccessCode) => {
    if (revoking() !== c.id) { setRevoking(c.id); return; }
    try { await del(`/api/auth/access-codes/${c.id}`); setRevoking(null); load(); } catch (e) { failed(e); }
  };
  const demo = async () => {
    setBusy(true);
    try {
      await post('/api/admin/appreview');
      showToast({ text: 'App Review account ready' });
      p.reloadUsers();
    } catch (e) { failed(e); } finally { setBusy(false); }
  };

  return (
    <section class="card" id="access-codes" style="grid-column: 1 / 3">
      <div style="display: flex; flex-wrap: wrap; gap: 8px; align-items: center; justify-content: space-between; margin-bottom: 14px">
        <h2 class="h2">Access codes</h2>
        <span style="display: inline-flex; gap: 8px">
          <button class="btn" disabled={busy()} onClick={demo} title="Create or reset the appreview account">App Review account</button>
          <button class="btn acc" style="background: var(--accent); color: var(--on-accent)" onClick={() => { setCreating(!creating()); setShown(''); }}>New code</button>
        </span>
      </div>

      <Show when={creating()}>
        <form style="display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-bottom: 14px" onSubmit={(e) => { e.preventDefault(); if (ready()) create(); }}>
          <select class="field" aria-label="Account" value={account()} onChange={(e) => setAccount(e.currentTarget.value)}>
            <option value="" disabled>Account</option>
            <For each={p.users}>{(u) => <option value={String(u.id)}>{u.name}</option>}</For>
            <option value={NEW}>New account…</option>
          </select>
          <Show when={account() === NEW}>
            <input class="field" aria-label="New account name" placeholder="Account name" maxlength="64" style="width: 150px" value={newName()} onInput={(e) => setNewName(e.currentTarget.value)} />
          </Show>
          <input class="field" aria-label="Label" placeholder="Label (App Review)" maxlength="80" style="width: 170px" value={label()} onInput={(e) => setLabel(e.currentTarget.value)} />
          <select class="field" aria-label="Expires" value={days()} onChange={(e) => setDays(e.currentTarget.value)}>
            <option value="0">Never expires</option>
            <option value="7">Expires in 7 days</option>
            <option value="30">Expires in 30 days</option>
            <option value="90">Expires in 90 days</option>
          </select>
          <button class="btn acc" type="submit" disabled={busy() || !ready()} style="background: var(--accent); color: var(--on-accent)">Create</button>
          <button class="btn" type="button" style="background: transparent; color: var(--sub)" onClick={() => setCreating(false)}>Cancel</button>
        </form>
      </Show>

      <Show when={shown()}>
        <div style="display: flex; gap: 8px; align-items: center; margin-bottom: 14px">
          <input class="field" readonly aria-label="New access code, shown once" value={shown()} onFocus={(e) => e.currentTarget.select()} style="flex: 1; font-family: ui-monospace, Menlo, monospace; font-size: 13px" />
          <button class="btn" onClick={copy}>Copy</button>
          <button class="btn" aria-label="Hide access code" style="background: transparent; color: var(--sub)" onClick={() => setShown('')}>Done</button>
        </div>
      </Show>

      <Show when={codes().length} fallback={<div style="font-size: 14px; color: var(--sub)">No access codes.</div>}>
        <div style="overflow-x: auto">
          <table style="width: 100%; border-collapse: collapse; min-width: 560px">
            <thead><tr><th class="th">Account</th><th class="th">Label</th><th class="th">Status</th><th class="th">Last used</th><th class="th">Expires</th><th class="th" /></tr></thead>
            <tbody>
              <For each={codes()}>
                {(c) => (
                  <tr>
                    <td class="td" style="font-weight: 600">{c.account_name}</td>
                    <td class="td" style="color: var(--sub)">{c.label || '—'}</td>
                    <td class="td" style="color: var(--sub)">{STATUS[c.status] ?? c.status}</td>
                    <td class="td" style="color: var(--sub)" title={c.last_used_ua || undefined}>{when(c.last_used_at)}{c.uses > 1 ? ` · ${c.uses} times` : ''}</td>
                    <td class="td" style="color: var(--sub)">{until(c.expires_at)}</td>
                    <td class="td" style="text-align: right">
                      <Show when={c.status === 'active' || c.status === 'pending'}>
                        <button class="btn" style="background: transparent; color: #C23A22" onClick={() => revoke(c)} onBlur={() => revoking() === c.id && setRevoking(null)}>
                          {revoking() === c.id ? 'Confirm revoke' : 'Revoke'}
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
