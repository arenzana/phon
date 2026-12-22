// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show } from 'solid-js';
import type { Show as ShowT } from '../api';
import { t } from '../i18n';

/** The small grey mark on a quiet show's artwork: a moon (dormant) or a check (finished). */
export function StatusMark(p: { status?: ShowT['status'] }) {
  return (
    <Show when={p.status === 'dormant' || p.status === 'finished'}>
      <span aria-label={p.status === 'dormant' ? t('show.status.dormant') : t('show.status.finished')} title={p.status === 'dormant' ? t('show.status.dormant') : t('show.status.finished')}
        style="position: absolute; right: 10px; bottom: 10px; width: 26px; height: 26px; border-radius: 13px; display: flex; align-items: center; justify-content: center; background: rgba(110,110,115,0.92); color: #FFFFFF; box-shadow: 0 1px 4px rgba(0,0,0,0.25)">
        {p.status === 'dormant'
          ? <svg style="width: 15px; height: 15px" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><path d="M20.5 14.6A8.5 8.5 0 0 1 9.4 3.5a8.5 8.5 0 1 0 11.1 11.1z" /></svg>
          : <svg style="width: 15px; height: 15px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12.5l4.5 4.5L19 7.5" /></svg>}
      </span>
    </Show>
  );
}
