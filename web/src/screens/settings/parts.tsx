// SPDX-License-Identifier: AGPL-3.0-or-later
import { For } from 'solid-js';
import type { JSX } from '@solidjs/web';
import { ApiError } from '../../api';
import { me, showToast, updateMe, patchSettings } from '../../state';
import { back } from '../../router';
import { Switch } from '../../ui/Switch';
import { t } from '../../i18n';
import './settings.css';

// Building blocks of the Settings screen and its sub-pages.

export const Group = (p: { children: JSX.Element }) => <div class="grp">{p.children}</div>;

/** The quiet chevron at the end of a row that opens a sub-page. */
export const Chevron = () => (
  <svg style="width: 14px; height: 14px; color: var(--faint); flex-shrink: 0" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M9 5l7 7-7 7" /></svg>
);

/** A row with a label and a switch. */
export function SwitchRow(p: { label: string; on: boolean; onChange: (on: boolean) => void; disabled?: boolean; knob?: string }) {
  return <div class="row">{p.label}<Switch label={p.label} on={p.on} onChange={p.onChange} disabled={p.disabled} knob={p.knob} /></div>;
}

/** A row showing its value; the whole row is a native picker (the system wheel on phones). */
export function SelectRow<T extends string | number>(p: { label: string; value: T; options: { value: T; label: string }[]; onChange: (v: T) => void }) {
  const current = () => p.options.find((o) => o.value === p.value)?.label ?? String(p.value);
  return (
    <div class="row">
      {p.label}
      <select class="cover" aria-label={p.label} value={String(p.value)}
        onChange={(e) => { const o = p.options.find((x) => String(x.value) === e.currentTarget.value); if (o) p.onChange(o.value); }}>
        <For each={p.options}>{(o) => <option value={String(o.value)}>{o.label}</option>}</For>
      </select>
      <span class="val">{current()}</span>
    </div>
  );
}

/** Sub-page title with a back button. */
export function SubHeader(p: { title: string; back?: string }) {
  return (
    <div style="display: flex; align-items: center; gap: 12px; padding: 0 4px 0 0">
      <button aria-label={t('settings.a11y.back')} onClick={() => back(p.back ?? '/settings')}
        style="width: 44px; height: 44px; border-radius: 22px; background: var(--card); border: 0; box-shadow: 0 1px 4px rgba(23,21,26,0.08); display: flex; align-items: center; justify-content: center; cursor: pointer; color: var(--ink); padding: 0; flex-shrink: 0">
        <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 5l-7 7 7 7" /></svg>
      </button>
      <h1 class="serif" style="font-size: 26px; letter-spacing: -0.3px; line-height: 1.1; min-width: 0">{p.title}</h1>
    </div>
  );
}

export const Page = (p: { children: JSX.Element }) => <div class="screen settings"><div style="max-width: 560px">{p.children}</div></div>;

export const failed = (e: unknown, text?: string) =>
  showToast({ text: e instanceof ApiError && e.status === 0 ? t('common.error.offline') : text ?? t('common.error.failed') });

/** Merges keys into the user's settings; never drops the others. */
export function setSettings(p: Record<string, any>) {
  const change: Record<string, any> = {};
  for (const [k, v] of Object.entries(p)) change[k] = v === undefined ? null : v;
  return patchSettings(change).catch((e) => failed(e));
}

export const settings = () => me()?.settings ?? {};

