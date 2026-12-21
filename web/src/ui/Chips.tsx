// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show } from 'solid-js';

// The filter chips above Queue and Library. design canvas Queue, Library.dc.html
export interface Chip { id: string; label: string; count: number; dot?: string }

export function Chips(p: { chips: Chip[]; value: string; onPick: (id: string) => void; label: string }) {
  return (
    <div class="hs" data-orn-pass role="group" aria-label={p.label} style="display: flex; gap: 8px; overflow-x: auto; margin: 0 -16px; padding: 14px 20px 0">
      <For each={p.chips} keyed={(c) => c.id}>
        {(c) => {
          const on = () => c().id === p.value;
          return (
            // 44 px hit target; the visible chip inside is 36 px.
            <button aria-pressed={on() ? 'true' : 'false'} onClick={() => p.onPick(c().id)}
              style={{ height: '44px', padding: '4px 0', border: 0, background: 'none', display: 'flex', 'align-items': 'center', font: 'inherit', cursor: 'pointer', 'flex-shrink': 0, color: 'inherit' }}>
              <span style={{ height: '36px', padding: c().dot ? '0 7px 0 11px' : '0 7px 0 12px', 'border-radius': '18px', display: 'flex', 'align-items': 'center', gap: '7px',
                'font-size': '15px', 'font-weight': 600, 'white-space': 'nowrap', 'box-sizing': 'border-box',
                background: on() ? 'var(--sel)' : 'var(--card)', color: on() ? 'var(--on-sel)' : 'var(--ink)', 'box-shadow': on() ? 'none' : '0 1px 3px rgba(23,21,26,0.08)' }}>
                <Show when={c().dot}><span style={{ width: '6px', height: '6px', 'border-radius': '3px', background: c().dot }} /></Show>
                {c().label}
                <span style={{ 'min-width': '22px', height: '22px', 'border-radius': '11px', padding: '0 6px', 'box-sizing': 'border-box', display: 'flex', 'align-items': 'center', 'justify-content': 'center',
                  'font-size': '12px', background: on() ? 'var(--sel-soft)' : 'var(--soft)' }}>{c().count}</span>
              </span>
            </button>
          );
        }}
      </For>
    </div>
  );
}
