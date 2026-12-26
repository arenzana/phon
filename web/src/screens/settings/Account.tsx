// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createSignal, onCleanup } from 'solid-js';
import { createRequest } from '../../request';
import { ApiError, del, get, patch, post } from '../../api';
import { me, showToast, updateMe } from '../../state';
import { addPasskey, deviceLabel, passkeysSupported } from '../../passkey';
import { ago } from '../../ui/units';
import { wipeLocal, stopPush } from '../../signout';
import { Group, Page, SubHeader, failed } from './parts';
import { t, type PlainKey } from '../../i18n';

// Settings › account: the name, the passkeys and the devices that sign this
// account in ("Link a device" makes a one-time code for another device), and
// deleting the account (two steps, no system dialog).
interface Passkey { id: number; name: string; created_at: string; last_used_at: string | null; backed_up: boolean }
interface Device { id: number; kind: 'device' | 'browser'; name: string; via: string; user_agent: string; created_at: string; last_used_at: string | null; current: boolean }
const VIA: Record<string, PlainKey> = { passkey: 'settings.account.via.passkey', invite: 'settings.account.via.invite', link: 'settings.account.via.link', recovery: 'settings.account.via.recovery', access_code: 'settings.account.via.accessCode' };
// Relative dates inside a line ("Added yesterday"): the lowercase, mid-sentence form.
const when = (iso: string) => ago(Date.parse(iso), undefined, true);
const deviceName = (d: Device) => d.name || (d.user_agent ? deviceLabel(d.user_agent) : d.kind === 'browser' ? t('settings.account.browser') : t('settings.account.device'));

const small = 'height: 36px; padding: 0 12px; border-radius: 18px; border: 0; font: inherit; font-size: 14px; font-weight: 600; cursor: pointer; background: transparent; color: var(--sub)';

export function Account() {
  // What is typed; until then the account's name.
  const [draft, setName] = createSignal<string | null>(null);
  const name = () => draft() ?? me()?.name ?? '';
  const [keys, { refetch, mutate }] = createRequest(() => get<{ passkeys: Passkey[] }>('/api/auth/passkeys').then((r) => r.passkeys));
  const [editing, setEditing] = createSignal<number | null>(null);
  const [label, setLabel] = createSignal('');
  const [adding, setAdding] = createSignal(false);
  const [deleting, setDeleting] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [devices, { refetch: refetchDevices }] = createRequest(() => get<{ devices: Device[] }>('/api/auth/devices').then((r) => r.devices));
  const [link, setLink] = createSignal<{ code: string; expires: number } | null>(null);
  const [now, setNow] = createSignal(Date.now());
  const tick = setInterval(() => setNow(Date.now()), 1000);
  onCleanup(() => clearInterval(tick));
  const linkLeft = () => {
    const l = link();
    if (!l) return '';
    const s = Math.max(0, Math.round((l.expires - now()) / 1000));
    return s ? t('settings.account.link.valid', { clock: `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}` }) : t('settings.account.link.expired');
  };
  const newLink = async () => {
    try {
      const r = await post<{ code: string; expires_at: string }>('/api/auth/devices/link', {});
      setLink({ code: r.code, expires: Date.parse(r.expires_at) });
    } catch (e) { failed(e); }
  };
  const signOutDevice = async (d: Device) => {
    if (!confirm(d.current ? t('settings.account.confirm.signOutThis') : t('settings.account.confirm.signOut', { name: deviceName(d) }))) return;
    try {
      if (d.current) await stopPush(); // while the session can still drop the server's copy
      await del(`/api/auth/devices/${d.id}`);
      if (d.current) { await wipeLocal(); location.assign('/signin'); return; }
      refetchDevices();
    } catch (e) { failed(e); }
  };
  const deviceLine = (d: Device) => {
    const parts = [d.current ? t('settings.account.device.this') : d.last_used_at ? t('settings.account.device.used', { when: when(d.last_used_at) }) : t('settings.account.device.added', { when: when(d.created_at) })];
    if (VIA[d.via]) parts.push(t(VIA[d.via]));
    if (d.kind === 'browser') parts.push(t('settings.account.device.browser'));
    return parts.join(' · ');
  };

  const deleteAccount = async () => {
    setBusy(true);
    try {
      await del('/api/me');
    } catch (e) {
      setBusy(false);
      if (e instanceof ApiError && e.status === 409) showToast({ text: t('settings.account.toast.onlyAdmin') });
      else failed(e);
      return;
    }
    // Nothing of the account stays on this device either.
    await wipeLocal();
    location.assign('/signin');
  };

  const saveName = () => {
    const n = name().trim();
    if (!n || n === me()?.name) { setName(me()?.name ?? ''); return; }
    updateMe({ name: n }).catch((e) => { setName(me()?.name ?? ''); failed(e); });
  };

  const rename = async (k: Passkey) => {
    const n = label().trim();
    setEditing(null);
    if (!n || n === k.name) return;
    mutate((list) => list?.map((x) => (x.id === k.id ? { ...x, name: n } : x)));
    try { await patch(`/api/auth/passkeys/${k.id}`, { name: n }); } catch (e) { failed(e); refetch(); }
  };

  const remove = async (k: Passkey) => {
    if (!confirm(t('settings.account.confirm.removePasskey', { name: k.name }))) return;
    try {
      await del(`/api/auth/passkeys/${k.id}`);
      refetch();
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) showToast({ text: t('settings.account.toast.lastPasskey') });
      else failed(e);
    }
  };

  const add = async () => {
    setAdding(true);
    try { await addPasskey(); refetch(); showToast({ text: t('settings.account.toast.passkeyAdded') }); } catch (e) {
      if (e instanceof ApiError) failed(e);
      /* cancelled in the system sheet: nothing to say */
    } finally { setAdding(false); }
  };

  const line = (k: Passkey) => {
    const parts = [t('settings.account.passkey.added', { when: when(k.created_at) })];
    if (k.last_used_at) parts.push(t('settings.account.passkey.used', { when: when(k.last_used_at) }));
    if (k.backed_up) parts.push(t('settings.account.passkey.synced'));
    return parts.join(' · ');
  };

  return (
    <Page>
      <SubHeader title={t('settings.account.title')} back="/settings/profile" />

      <div class="box" style="margin-top: 20px">
        <label class="row">{t('settings.account.name')}
          <input class="inline" aria-label={t('settings.account.name')} maxlength="80" autocomplete="name" value={name()} onInput={(e) => setName(e.currentTarget.value)}
            onBlur={saveName} onKeyDown={(e) => { if (e.key === 'Enter') e.currentTarget.blur(); if (e.key === 'Escape') { setName(me()?.name ?? ''); e.currentTarget.blur(); } }} />
        </label>
        <div class="row">{t('settings.account.role')}<span class="val">{me()?.is_admin ? t('settings.account.roleAdmin') : t('settings.account.roleMember')}</span></div>
      </div>

      <Group>{t('settings.account.passkeys')}</Group>
      <div class="box">
        <For each={keys() ?? []}>
          {(k) => (
            <div class="row" style="min-height: 64px">
              <Show when={editing() === k.id} fallback={
                <div style="flex: 1; min-width: 0">
                  <div class="ellipsis">{k.name}</div>
                  <div class="ellipsis" style="font-size: 13px; color: var(--sub); margin-top: 2px">{line(k)}</div>
                </div>}>
                <input aria-label={t('settings.account.passkeyName')} maxlength="64" value={label()} ref={(el) => queueMicrotask(() => el.focus())}
                  onInput={(e) => setLabel(e.currentTarget.value)} onBlur={() => rename(k)}
                  onKeyDown={(e) => { if (e.key === 'Enter') e.currentTarget.blur(); if (e.key === 'Escape') { setLabel(k.name); e.currentTarget.blur(); } }}
                  style="flex: 1; min-width: 0; height: 40px; border: 0; border-radius: 12px; background: var(--soft); color: var(--ink); font: inherit; font-size: 16px; padding: 0 12px" />
              </Show>
              <Show when={editing() !== k.id}>
                <button style={small} onClick={() => { setLabel(k.name); setEditing(k.id); }} aria-label={t('settings.account.a11y.rename', { name: k.name })}>{t('settings.account.rename')}</button>
                <button style={small} onClick={() => remove(k)} aria-label={t('settings.account.a11y.remove', { name: k.name })}>{t('settings.account.remove')}</button>
              </Show>
            </div>
          )}
        </For>
        <button class="row act" disabled={adding() || !passkeysSupported()} onClick={add} style={adding() || !passkeysSupported() ? 'opacity: 0.5' : ''}>{t('settings.account.addPasskey')}</button>
      </div>

      <Group>{t('settings.account.devicesGroup')}</Group>
      <div class="box">
        <For each={devices() ?? []}>
          {(d) => (
            <div class="row" style="min-height: 64px">
              <div style="flex: 1; min-width: 0">
                <div class="ellipsis">{deviceName(d)}</div>
                <div class="ellipsis" style="font-size: 13px; color: var(--sub); margin-top: 2px">{deviceLine(d)}</div>
              </div>
              <button style={small} onClick={() => signOutDevice(d)} aria-label={t('settings.account.a11y.signOut', { name: deviceName(d) })}>{t('settings.account.signOut')}</button>
            </div>
          )}
        </For>
        <Show when={link()} fallback={<button class="row act" onClick={newLink}>{t('settings.account.link')}</button>}>
          {(l) => (
            <div style="padding: 16px">
              <div style="font-family: ui-monospace, Menlo, monospace; font-size: 28px; font-weight: 600; letter-spacing: 3px; text-align: center; user-select: all">{l().code}</div>
              <div style="font-size: 14px; color: var(--sub); text-align: center; margin-top: 8px">{t('settings.account.link.hint', { left: linkLeft() })}</div>
              <div style="display: flex; justify-content: center; margin-top: 10px">
                <button style={small} onClick={() => { setLink(null); refetchDevices(); }}>{t('settings.account.link.done')}</button>
              </div>
            </div>
          )}
        </Show>
      </div>

      <div class="box" style="margin-top: 24px">
        <a class="row act" href="/api/export" download>{t('settings.account.export')}</a>
      </div>
      <div class="foot">{t('settings.account.export.hint')}</div>

      <div class="box" style="margin-top: 24px">
        <Show when={deleting()} fallback={
          <button class="row" style="color: #C23A22; font-weight: 600" onClick={() => setDeleting(true)}>{t('settings.account.delete')}</button>}>
          <div style="padding: 16px">
            <div style="font-size: 15px; color: var(--sub)">{t('settings.account.delete.warning')}</div>
            <div style="display: flex; gap: 8px; justify-content: flex-end; margin-top: 14px">
              <button style={small + '; color: var(--ink); height: 44px; padding: 0 16px'} disabled={busy()} onClick={() => setDeleting(false)}>{t('settings.account.delete.cancel')}</button>
              <button style={small + '; background: #C23A22; color: #FFFFFF; height: 44px; padding: 0 16px; border-radius: 22px' + (busy() ? '; opacity: 0.5' : '')}
                disabled={busy()} onClick={deleteAccount} ref={(el) => queueMicrotask(() => el.focus())}>{t('settings.account.delete')}</button>
            </div>
          </div>
        </Show>
      </div>
    </Page>
  );
}
