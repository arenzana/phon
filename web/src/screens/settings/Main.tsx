// SPDX-License-Identifier: AGPL-3.0-or-later
import { soundDefault } from '../player/sound';
import { supported as cellularSupported, downloadOnCellular, streamOnCellular, setDownloadOnCellular, setStreamOnCellular } from '../../cellular';
import { For, Show, createSignal, onCleanup, onSettled } from 'solid-js';
import { createRequest } from '../../request';
import { api, get, post, ApiError, type User } from '../../api';
import { wipeLocal, stopPush } from '../../signout';
import { me, showToast, updateMe, setMe, refresh, downloadPrefs } from '../../state';
import { ACCENTS, ACCENT_NAMES, accentFill, DARK_THEMES, DEFAULT_ACCENT, LIGHT_THEMES, THEMES, resolveTheme, systemPair, type ThemeId } from '../../theme';
import { SIZES, sizeStep, setSizeStep } from '../../size';
import { signOut } from '../../passkey';
import { link } from '../../router';
import { bytes } from '../../ui/units';
import { Chevron, Group, Page, SelectRow, SwitchRow, failed, setSettings, settings } from './parts';
import { pushState, checkPush, setPush, testPush } from './push';
import { platform } from '../../platform';
import { setDebugEnabled } from '../../debuglog';
import { TitleOrnament } from '../../ui/TitleOrnament';
import { Switch } from '../../ui/Switch';
import { reduceMotion, setReduceMotion, systemReducesMotion } from '../../motion';
import { t, LOCALES, AUTONYMS, langChoice, setLangChoice, type LangChoice } from '../../i18n';
import { secs, speed } from '../../i18n/fmt';
import { fetchStats, shortDuration } from './statsdata';
import { dropListens } from '../../listens';

// Settings: design canvas Settings, plus the account, notification and
// storage rows the brief asks for, in the same row vocabulary.

export const SPEEDS = [0.8, 0.9, 1, 1.1, 1.2, 1.3, 1.4, 1.5, 1.6, 1.8, 2, 2.5, 3];
export const speedLabel = (n: number) => speed(n);
const SKIPS = [[10, 10], [10, 30], [15, 15], [15, 30], [15, 45], [30, 30], [30, 60]];

// A function, not a constant: the labels follow the language.
const limits = () => [1e9, 2e9, 5e9, 10e9, 20e9, 50e9].map((n) => ({ value: n, label: bytes(n) })).concat({ value: 0, label: t('settings.downloads.noLimit') });

export function Main() {
  const u = () => me() as User;
  const accent = () => u().accent || DEFAULT_ACCENT;
  const s = settings;
  const [size, setSize] = createSignal(sizeStep());
  const [passkeys] = createRequest(() => get<{ devices: unknown[] }>('/api/auth/devices').then((r) => r.devices.length).catch(() => 0));
  const [ai] = createRequest(() => get<{ jobs: { id: string; name: string; runs: string; via: string }[] }>('/api/ai').catch(() => null));
  // Apple devices that can transcribe (registered by the native app).
  const [voices] = createRequest(() => get<{ voices: unknown[] }>('/api/voices').then((r) => r.voices.length).catch(() => 0));
  const [edgeDevices] = createRequest(() => get<{ devices: { device: string; class: string; model: string }[]; server_enabled: boolean }>('/api/devices').catch(() => null));
  const deviceLine = () => {
    const d = edgeDevices()?.devices ?? [];
    // Product names stay as they are; only the fallback is translated.
    const names = d.map((x) => ({ mac: 'Mac', iphone: 'iPhone', ipad: 'iPad' } as Record<string, string>)[x.class] ?? t('settings.devices.apple'));
    return names.length === 1 ? t('settings.devices.one', { device: names[0] }) : t('settings.devices.many', { n: names.length });
  };
  const [used] = createRequest(() => platform.downloads.used().catch(() => null));
  const prefs = () => downloadPrefs(u());
  const debugOn = () => (s().debug ?? u().is_admin) === true;
  const flipDebug = (on: boolean) => { setDebugEnabled(on); setSettings({ debug: on }); };
  const [invite, setInvite] = createSignal('');
  const scheme = window.matchMedia('(prefers-color-scheme: dark)');
  const [dark, setDark] = createSignal(scheme.matches);
  const onScheme = (e: MediaQueryListEvent) => setDark(e.matches);
  scheme.addEventListener('change', onScheme);
  onCleanup(() => scheme.removeEventListener('change', onScheme));
  onSettled(() => { void checkPush(); });

  const pickTheme = (t: ThemeId | 'system') => updateMe({ theme: t }).catch((e) => failed(e));
  const pair = () => systemPair({ light: s().theme_light, dark: s().theme_dark });
  const shownTheme = () => resolveTheme(u().theme, pair(), dark());
  // Swatches show the shade this theme uses (Burgundy is lighter on dark themes).
  const fill = (hex: string) => accentFill(hex, THEMES[shownTheme()].dark);
  const pickPair = (side: 'light' | 'dark', t: ThemeId) => setSettings({ ['theme_' + side]: t });
  // Every pick is stored as chosen, the default too, so a later change of default moves only people who never picked.
  const pickAccent = (hex: string) => updateMe({ accent: hex }).catch((e) => failed(e));

  const newInvite = async () => {
    try {
      const r = await post<{ code: string }>('/api/auth/invites');
      setInvite(`${location.origin}/signin?invite=${encodeURIComponent(r.code)}`);
    } catch (e) { failed(e); }
  };
  const copy = async (text: string) => {
    try { await navigator.clipboard.writeText(text); showToast({ text: t('settings.toast.linkCopied') }); } catch { showToast({ text: t('settings.toast.copyFailed') }); }
  };

  const doSignOut = async () => {
    if (navigator.onLine === false) { showToast({ text: t('settings.toast.signOutOffline') }); return; }
    await stopPush(); // while the session can still drop the server's copy
    try { await signOut(); } catch (e) {
      // Offline: still signed in on the server, so say so rather than pretend.
      if (e instanceof ApiError && e.status === 0) { showToast({ text: t('settings.toast.signOutOffline') }); return; }
      /* any other answer: the session is gone either way */
    }
    await wipeLocal();
    setMe(null);
    location.assign('/signin');
  };

  const test = async () => {
    try {
      const n = await testPush();
      showToast({ text: n === null ? t('settings.toast.pushNotSetUp') : n ? t('settings.toast.testSent') : t('settings.toast.noDevice') });
    } catch (e) { failed(e); }
  };
  const flipPush = async (on: boolean) => {
    try { await setPush(on); } catch (e) { failed(e); }
  };

  const devices = () => (passkeys() === undefined ? '' : t('settings.account.devices', { n: passkeys()! }));
  // The account row opens Profile and says how much was heard this year.
  const [year] = createRequest(() => fetchStats('year').catch(() => null));
  const summary = () => { const y = year(); return y && y.listened_s >= 60 ? t('settings.profile.summary', { duration: shortDuration(y.listened_s) }) : devices(); };
  const historyOn = () => s().listening_history !== false;
  const flipHistory = async (on: boolean) => {
    await setSettings({ listening_history: on ? undefined : false });
    if (on) return;
    dropListens();
    if (confirm(t('settings.history.confirmDelete'))) await deleteHistory();
  };
  const deleteHistory = async () => {
    try { await api('DELETE', '/api/listens'); showToast({ text: t('settings.history.deleted') }); } catch (e) { failed(e); }
  };

  return (
    <Page>
      <TitleOrnament tab="settings" />
      <h1 class="serif" style="margin: 0; padding: 8px 4px 0; font-size: 26px; letter-spacing: -0.3px; line-height: 1.1">{t('settings.title')}</h1>

      <div class="box" style="margin-top: 20px">
        <a class="row" {...link('/settings/profile')} style="min-height: 72px">
          <div style={{ width: '44px', height: '44px', 'border-radius': '22px', color: '#FFFFFF', display: 'flex', 'align-items': 'center', 'justify-content': 'center', 'font-weight': 700, 'font-size': '18px', background: 'var(--accent)', 'flex-shrink': 0 }}>{(u().name || '?').trim().charAt(0).toUpperCase()}</div>
          <div style="min-width: 0">
            <div class="ellipsis" style="font-weight: 600">{u().name}</div>
            <div style="font-size: 13px; color: var(--sub)">{t('settings.account.via', { role: u().is_admin ? t('settings.account.roleAdmin') : t('settings.account.roleMember') })}</div>
          </div>
          <span class="val" style="white-space: nowrap; flex-shrink: 0">{summary()}</span>
        </a>
        <Show when={u().is_admin}>
          <button class="row" onClick={newInvite}>{t('settings.invite')}<span class="val act">{t('settings.invite.new')}</span></button>
          <Show when={invite()}>
            <div class="row" style="padding-top: 8px; padding-bottom: 8px">
              <input aria-label={t('settings.invite.a11y.link')} readonly value={invite()} onFocus={(e) => e.currentTarget.select()}
                style="flex: 1; min-width: 0; height: 40px; border: 0; border-radius: 12px; background: var(--soft); color: var(--ink); font: inherit; font-size: 14px; padding: 0 12px" />
              <button onClick={() => copy(invite())} class="acc" style="height: 40px; padding: 0 14px; border-radius: 20px; border: 0; background: var(--accent); color: var(--on-accent); font-weight: 600; font-size: 14px; cursor: pointer">{t('common.copy')}</button>
            </div>
          </Show>
        </Show>
      </div>

      <Group>{t('settings.group.appearance')}</Group>
      <div class="box" style="padding: 12px; display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px">
        <For each={Object.keys(THEMES) as ThemeId[]}>
          {(k) => <ThemeTile id={k} on={k === shownTheme()} onPick={() => pickTheme(k)} />}
        </For>
      </div>
      <div class="box" style="margin-top: 10px">
        <SwitchRow label={t('settings.theme.matchSystem')} knob="#FFFFFF" on={u().theme === 'system'} onChange={(on) => pickTheme(on ? 'system' : shownTheme())} />
        <Show when={u().theme === 'system'}>
          <For each={[['light', 'settings.theme.light', LIGHT_THEMES], ['dark', 'settings.theme.dark', DARK_THEMES]] as const}>
            {([side, label, ids]) => (
              <div class="row" style="gap: 12px">
                <span style="flex: 1">{t(label)}</span>
                <div style="display: grid; grid-template-columns: repeat(2, 76px); gap: 8px; padding: 8px 0">
                  <For each={ids}>
                    {(k) => <ThemeTile id={k} small on={pair()[side] === k} onPick={() => pickPair(side, k)} />}
                  </For>
                </div>
              </div>
            )}
          </For>
        </Show>
      </div>

      <div class="box" style="margin-top: 10px">
        <div class="row" style="gap: 12px">
          <div style="flex: 1; min-width: 0">
            <div>{t('settings.motion')}</div>
            <div style="font-size: 13px; color: var(--sub); margin-top: 2px">{systemReducesMotion() ? t('settings.motion.system') : t('settings.motion.hint')}</div>
          </div>
          <Switch label={t('settings.motion')} on={reduceMotion()} disabled={systemReducesMotion()} onChange={setReduceMotion} />
        </div>
      </div>

      <div class="box" style="margin-top: 10px; padding: 14px 16px">
        <div style="font-size: 16px; margin-bottom: 12px">{t('settings.icon')}</div>
        <div style="display: flex; gap: 14px">
          <For each={[['dark', 'settings.icon.dark'], ['light', 'settings.icon.light']] as const}>
            {([id, name]) => {
              const on = () => (u().icon || 'dark') === id;
              return (
                <button aria-label={t(name)} aria-pressed={on() ? 'true' : 'false'} onClick={() => updateMe({ icon: id }).catch((e) => failed(e))}
                  style={{ border: 0, padding: 0, background: 'none', cursor: 'pointer', 'border-radius': '12px', 'box-shadow': on() ? '0 0 0 2px var(--card), 0 0 0 4px var(--accent-line)' : 'inset 0 0 0 1px rgba(128,128,128,0.25)' }}>
                  <img src={`/icons/${id}-192.png`} alt="" style="width: 44px; height: 44px; display: block" />
                </button>
              );
            }}
          </For>
        </div>
      </div>

      <div class="box" style="margin-top: 10px; padding: 14px 16px">
        <div style="display: flex; align-items: baseline; justify-content: space-between; margin-bottom: 12px"><span style="font-size: 16px">{t('settings.size')}</span><span style="font-size: 14px; color: var(--faint)">{t(SIZES[size()].label)}</span></div>
        <div style="display: flex; align-items: center; gap: 12px">
          <span aria-hidden="true" style="font-size: 13px; font-weight: 600; color: var(--sub)">A</span>
          <div role="radiogroup" aria-label={t('settings.size.a11y.group')} style="flex: 1; position: relative; height: 28px; display: flex; align-items: center; justify-content: space-between">
            <span style="position: absolute; left: 7px; right: 7px; top: 13px; height: 2px; border-radius: 1px; background: var(--track)" />
            <For each={SIZES}>
              {(z, i) => {
                const on = () => size() === i();
                return (
                  <button role="radio" aria-checked={on() ? 'true' : 'false'} aria-label={t(z.label)} onClick={() => { setSizeStep(i()); setSize(i()); }}
                    style="position: relative; width: 28px; height: 28px; border: 0; padding: 0; background: none; cursor: pointer; display: flex; align-items: center; justify-content: center">
                    <span style={{ width: on() ? '22px' : '8px', height: on() ? '22px' : '8px', 'border-radius': '50%', background: on() ? '#FFFFFF' : 'var(--faint)',
                      'box-shadow': on() ? '0 1px 4px rgba(0,0,0,0.25), 0 0 0 0.5px rgba(0,0,0,0.08)' : 'none' }} />
                  </button>
                );
              }}
            </For>
          </div>
          <span aria-hidden="true" style="font-size: 20px; font-weight: 600; color: var(--sub)">A</span>
        </div>
      </div>

      {/* Per device, like the size. Languages are written in themselves. */}
      <div class="box" style="margin-top: 10px">
        <SelectRow<LangChoice> label={t('settings.appearance.language')} value={langChoice()}
          options={[{ value: 'auto', label: t('settings.appearance.language.auto') }, ...LOCALES.map((l) => ({ value: l, label: AUTONYMS[l] }))]}
          onChange={(v) => { void setLangChoice(v); }} />
      </div>

      <Group>{t('settings.group.accent')}</Group>
      <div class="box" style="padding: 14px 12px; display: flex; justify-content: space-between">
        <For each={ACCENTS}>
          {(hex, i) => {
            const sel = () => hex.toLowerCase() === accent().toLowerCase();
            return (
              <button aria-label={t(ACCENT_NAMES[i()])} aria-pressed={sel() ? 'true' : 'false'} onClick={() => pickAccent(hex)}
                style={{ width: '40px', height: '40px', 'border-radius': '20px', border: 0, cursor: 'pointer', padding: 0, display: 'flex', 'align-items': 'center', 'justify-content': 'center', background: fill(hex),
                  'box-shadow': sel() ? '0 0 0 3px var(--card), 0 0 0 5px ' + fill(hex) : 'none' }}>
                <Show when={sel()}>
                  <svg style="width: 18px; height: 18px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="#FFFFFF" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12.5l4.5 4.5L19 7.5" /></svg>
                </Show>
              </button>
            );
          }}
        </For>
      </div>

      <Group>{t('settings.group.playback')}</Group>
      <div class="box">
        <SelectRow label={t('settings.playback.speed')} value={Number(s().speed) || 1} options={SPEEDS.map((n) => ({ value: n, label: speedLabel(n) }))}
          onChange={(v) => setSettings({ speed: v === 1 ? undefined : v })} />
        <SelectRow label={t('settings.playback.skip')} value={`${s().skip_back ?? 15}/${s().skip_forward ?? 30}`}
          options={SKIPS.map(([b, f]) => ({ value: `${b}/${f}`, label: t('settings.playback.skipValue', { back: secs(b), forward: secs(f) }) }))}
          onChange={(v) => { const [b, f] = v.split('/').map(Number); setSettings({ skip_back: b, skip_forward: f }); }} />
        <a class="row" {...link('/settings/audio')}>{t('settings.playback.cleanup')}<span class="val">{soundDefault('sound_processing') ? t('settings.playback.cleanup.on') : t('settings.playback.cleanup.off')}</span><Chevron /></a>
        <SwitchRow label={t('settings.playback.continue')} on={s().continue_queue !== false} onChange={(on) => setSettings({ continue_queue: on })} />
        {/* "Don't wake assistants" is hidden while wake-word protection is postponed. */}
        <SelectRow label={t('settings.playback.bleep')} value={s().audio?.bleep || 'off'}
          options={[{ value: 'off', label: t('settings.playback.bleep.off') }, { value: 'mute', label: t('settings.playback.bleep.mute') }, { value: 'bleep', label: t('settings.playback.bleep.bleep') }]}
          onChange={(v) => setSettings({ audio: { ...(s().audio ?? {}), bleep: v } })} />
        <a class="row" {...link('/settings/words')}>{t('settings.playback.words')}<span class="val">{(s().audio?.bleep_words ?? []).length ? t('settings.playback.words.own', { n: (s().audio.bleep_words as string[]).length }) : t('settings.playback.words.builtIn')}</span><Chevron /></a>
      </div>

      <Group>{t('settings.group.speakers')}</Group>
      <div class="box">
        <a class="row" {...link('/settings/voices')}>{t('settings.voices')}<span class="val">{voices() ? t('settings.voices.count', { n: voices()! }) : t('settings.voices.none')}</span><Chevron /></a>
      </div>

      <Group>{t('settings.group.ads')}</Group>
      <div class="box">
        <SwitchRow label={t('settings.ads.inserted')} on={s().skip_ads !== false} onChange={(on) => setSettings({ skip_ads: on })} />
        <SwitchRow label={t('settings.ads.sponsors')} on={s().skip_sponsors !== false} onChange={(on) => setSettings({ skip_sponsors: on })} />
      </div>

      {/* The AI stack is the server's; nothing to choose here. */}
      <Show when={ai()?.jobs.length}>
        <Group>{t('settings.group.ai')}</Group>
        <div class="box">
          <For each={ai()!.jobs}>
            {(j) => (
              <div class="row" style="min-height: 64px">
                <div style="flex: 1; min-width: 0">
                  <div>{j.name}</div>
                  <div class="ellipsis" style="font-size: 13px; color: var(--sub); margin-top: 2px">{j.runs}</div>
                </div>
              </div>
            )}
          </For>
        </div>
      </Show>
      <Show when={edgeDevices()?.devices.length && edgeDevices()!.server_enabled}>
        <div class="box" style="margin-top: 12px">
          <SwitchRow label={t('settings.devices.use')} on={s().use_device_analysis !== false} onChange={(on) => setSettings({ use_device_analysis: on ? undefined : false })} />
        </div>
        <div style="font-size: 13px; color: var(--sub); padding: 8px 18px 0; line-height: 1.4">{deviceLine()}</div>
      </Show>

      <Group>{t('settings.group.feeds')}</Group>
      <div class="box">
        <div class="row">OPML
          <span class="val" style="display: flex; align-items: center; gap: 4px; margin-right: -10px">
            <label class="act" style="position: relative; height: 44px; display: flex; align-items: center; padding: 0 10px; cursor: pointer">{t('settings.opml.import')}
              <input type="file" aria-label={t('settings.opml.a11y.import')} accept=".opml,.xml,text/xml,text/x-opml,application/xml" style="position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; cursor: pointer"
                onChange={(e) => { const f = e.currentTarget.files?.[0]; e.currentTarget.value = ''; if (f) importOPML(f); }} />
            </label>
            <a class="act" href="/api/opml" download="phon.opml" style="height: 44px; display: flex; align-items: center; padding: 0 10px; text-decoration: none">{t('settings.opml.export')}</a>
          </span>
        </div>
      </div>

      <Group>{t('settings.group.notifications')}</Group>
      <div class="box">
        <SwitchRow label={t('settings.push.newEpisodes')} on={pushState() === 'on'} disabled={pushState() === 'unavailable' || pushState() === 'loading' || pushState() === 'blocked'} onChange={flipPush} />
        <Show when={pushState() === 'on'}>
          <button class="row" onClick={test}>{t('settings.push.test')}<span class="val act">{t('settings.push.send')}</span></button>
        </Show>
      </div>

      <Group>{t('settings.group.downloads')}</Group>
      <div class="box" id="downloads">
        <SwitchRow label={t('settings.downloads.queued')} on={prefs().on} onChange={(on) => setSettings({ download_queued: on })} />
        <SelectRow label={t('settings.downloads.limit')} value={prefs().limit} options={limits()} onChange={(v) => setSettings({ download_limit: Number(v) })} />
        <a class="row" {...link('/library/downloads')}>{t('settings.downloads.device')}<span class="val">{typeof used() === 'number' ? bytes(used()!) : ''}</span><Chevron /></a>
      </div>

      {/* Only where the browser can tell cellular from Wi-Fi (cellular.ts): Chrome on Android. */}
      <Show when={cellularSupported()}>
        <Group>{t('cellular.group')}</Group>
        <div class="box" id="cellular">
          <SwitchRow label={t('cellular.downloadSetting')} on={downloadOnCellular()} onChange={setDownloadOnCellular} />
        </div>
        <p class="foot">{t('cellular.downloadFooter')}</p>
        <div class="box">
          <SwitchRow label={t('cellular.streamSetting')} on={streamOnCellular()} onChange={setStreamOnCellular} />
        </div>
        <p class="foot">{t('cellular.streamFooter')}</p>
      </Show>

      <Group>{t('settings.group.history')}</Group>
      <div class="box">
        <SwitchRow label={t('settings.history.toggle')} on={historyOn()} onChange={(on) => { void flipHistory(on); }} />
        <button class="row act" onClick={() => { if (confirm(t('settings.history.confirmDeleteNow'))) void deleteHistory(); }}>{t('settings.history.delete')}</button>
      </div>
      <div class="foot">{t('settings.history.hint')}</div>

      <Group>{t('settings.group.support')}</Group>
      <div class="box">
        <SwitchRow label={t('settings.debug')} on={debugOn()} onChange={flipDebug} />
        <a class="row" href="/privacy" target="_blank" rel="noopener">{t('settings.privacy')}<span class="val" /><Chevron /></a>
      </div>

      <div class="box" style="margin-top: 24px">
        <Show when={u().is_admin}>
          <a class="row" {...link('/admin')}>{t('settings.admin')}<span class="val" /><Chevron /></a>
        </Show>
        <button class="row act" onClick={doSignOut}>{t('settings.signOut')}</button>
      </div>
      {/* Desert Ant's licence asks for this credit once in the product. */}
      <div style="font-size: 13px; color: var(--sub); text-align: center; margin: 22px 0 8px">
        {t('settings.credit')} <a href="https://desertant.com" target="_blank" rel="noopener" style="color: inherit">{t('settings.credit.link')}</a>
      </div>
    </Page>
  );
}

async function importOPML(f: File) {
  try {
    const r = await api<{ added: number; skipped: string[] }>('POST', '/api/opml', undefined, await f.text());
    const added = t('settings.toast.added', { n: r.added });
    showToast({ text: r.skipped.length ? t('settings.toast.addedSkipped', { added, n: r.skipped.length }) : added });
    refresh();
  } catch (e) { failed(e, t('settings.toast.badFile')); }
}

/** A theme swatch: a tiny card on the theme's background, with its name. */
function ThemeTile(p: { id: ThemeId; on: boolean; small?: boolean; onPick: () => void }) {
  const m = THEMES[p.id];
  return (
    <button aria-label={t(m.name)} aria-pressed={p.on ? 'true' : 'false'} onClick={p.onPick}
      style="border: 0; padding: 0; background: none; cursor: pointer; font: inherit; color: var(--ink); display: flex; flex-direction: column; align-items: center; gap: 6px">
      <span style={{ width: '100%', height: p.small ? '44px' : '64px', 'border-radius': p.small ? '11px' : '14px', 'box-sizing': 'border-box', padding: p.small ? '0 7px' : '0 9px', display: 'flex', 'flex-direction': 'column', 'justify-content': 'center', gap: p.small ? '4px' : '5px', background: m.bg,
        'box-shadow': p.on ? '0 0 0 2px var(--card), 0 0 0 4px var(--accent-line)' : 'inset 0 0 0 1px rgba(128,128,128,0.3)' }}>
        <span style={{ height: p.small ? '9px' : '14px', 'border-radius': '4px', background: m.card }} />
        <span style={{ height: p.small ? '4px' : '5px', width: '70%', 'border-radius': '3px', background: m.ink }} />
        <span style={{ height: p.small ? '4px' : '5px', width: '45%', 'border-radius': '3px', background: 'var(--accent)' }} />
      </span>
      <span style={{ 'font-size': p.small ? '12px' : '13px', 'font-weight': 600 }}>{t(m.name)}</span>
    </button>
  );
}
