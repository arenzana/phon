// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show } from 'solid-js';
import { toast, hideToast } from '../state';
import { t } from '../i18n';

// "Added to Queue · Undo", floating above the dock. design canvas Main
export function Toast(p: { bottom?: string }) {
  return (
    <Show when={toast()}>
      {(msg) => (
        <div role="status" style={{ position: 'fixed', left: '28px', right: '28px', bottom: p.bottom ?? 'calc(156px + var(--safe-bottom))', 'max-width': '420px', margin: '0 auto', 'z-index': 30,
          background: 'var(--sel)', color: 'var(--on-sel)', 'border-radius': '22px', padding: '0 8px 0 18px', height: '48px', display: 'flex',
          'align-items': 'center', 'justify-content': 'space-between', 'font-size': '15px', 'box-shadow': '0 10px 28px rgba(23,21,26,0.3)' }}>
          <span>{msg().text}</span>
          <Show when={msg().undo}>
            <button onClick={() => { const u = msg().undo; hideToast(); u?.(); }}
              style="background: none; border: 0; color: #AEB9FF; font: inherit; font-weight: 600; cursor: pointer; height: 44px; padding: 0 10px">{t('app.toast.undo')}</button>
          </Show>
        </div>
      )}
    </Show>
  );
}
