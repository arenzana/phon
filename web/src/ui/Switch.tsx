// SPDX-License-Identifier: AGPL-3.0-or-later
// The on/off switch of the Settings artboard (52 × 32, accent track when on).
export function Switch(p: { label: string; on: boolean; onChange: (on: boolean) => void; disabled?: boolean; knob?: string }) {
  return (
    <button role="switch" classList={{ acc: p.on }} aria-checked={p.on ? 'true' : 'false'} aria-label={p.label} disabled={p.disabled} onClick={() => p.onChange(!p.on)}
      style={{ 'margin-left': 'auto', width: '52px', height: '32px', 'border-radius': '16px', border: 0, padding: '3px', cursor: p.disabled ? 'default' : 'pointer', opacity: p.disabled ? 0.55 : 1, display: 'flex', 'flex-shrink': 0,
        background: p.on ? 'var(--accent)' : 'var(--soft2)', 'justify-content': p.on ? 'flex-end' : 'flex-start' }}>
      <span style={{ width: '26px', height: '26px', 'border-radius': '13px', background: p.knob ?? (p.on ? 'var(--knob-on)' : 'var(--card)'), 'box-shadow': '0 1px 3px rgba(0,0,0,0.25)' }} />
    </button>
  );
}
