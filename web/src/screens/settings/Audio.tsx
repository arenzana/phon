// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show } from 'solid-js';
import { Group, Page, SelectRow, SubHeader, SwitchRow, setSettings, settings } from './parts';

// Settings › audio clean-up: the user's default render settings (settings.audio,
// see internal/render/settings.go). Shows can still override them.
export const AUDIO_DEFAULTS = { hum: 'auto', rumble: 80, denoise: 'afftdn', clarity: true, deess: true, compress: false, mono: false, trim: false, loudness: -16, codec: 'aac', bitrate: '96k' };
type Audio = typeof AUDIO_DEFAULTS;

const FORMATS = ['aac/64k', 'aac/96k', 'aac/128k', 'opus/32k', 'opus/48k', 'opus/64k'];

export function AudioSettings() {
  const a = (): Audio => ({ ...AUDIO_DEFAULTS, ...(settings().audio ?? {}) });
  const custom = () => !!settings().audio && Object.keys(settings().audio).length > 0;
  const set = (p: Partial<Audio>) => setSettings({ audio: { ...(settings().audio ?? {}), ...p } });

  return (
    <Page>
      <SubHeader title="Audio clean-up" />

      <Group>Voice</Group>
      <div class="box">
        <SwitchRow label="Clarity" on={a().clarity} onChange={(v) => set({ clarity: v })} />
        <SwitchRow label="Soften sibilance" on={a().deess} onChange={(v) => set({ deess: v })} />
        <SwitchRow label="Even out volume" on={a().compress} onChange={(v) => set({ compress: v })} />
        <SwitchRow label="Shorten silences" on={a().trim} onChange={(v) => set({ trim: v })} />
      </div>

      <Group>Noise</Group>
      <div class="box">
        <SelectRow label="Noise reduction" value={a().denoise || 'off'} onChange={(v) => set({ denoise: v })}
          options={[{ value: 'off', label: 'Off' }, { value: 'afftdn', label: 'Standard' }, { value: 'rnnoise', label: 'Strong' }]} />
        <SelectRow label="Hum" value={a().hum || 'off'} onChange={(v) => set({ hum: v })}
          options={[{ value: 'off', label: 'Off' }, { value: 'auto', label: 'Automatic' }, { value: '50', label: '50 Hz' }, { value: '60', label: '60 Hz' }]} />
        <SelectRow label="Rumble" value={a().rumble} onChange={(v) => set({ rumble: v })}
          options={[0, 60, 80, 100, 120, 150].map((n) => ({ value: n, label: n ? `Below ${n} Hz` : 'Off' }))} />
      </div>

      <Group>Output</Group>
      <div class="box">
        <SelectRow label="Loudness" value={a().loudness} onChange={(v) => set({ loudness: v })}
          options={[0, -14, -16, -19, -23].map((n) => ({ value: n, label: n ? `${n} LUFS` : 'Leave as is' }))} />
        <SwitchRow label="Mono" on={a().mono} onChange={(v) => set({ mono: v })} />
        <SelectRow label="Format" value={`${a().codec}/${a().bitrate}`} onChange={(v) => { const [codec, bitrate] = v.split('/'); set({ codec, bitrate }); }}
          options={FORMATS.map((f) => { const [c, b] = f.split('/'); return { value: f, label: `${c === 'aac' ? 'AAC' : 'Opus'} ${b.replace('k', ' kbps')}` }; })} />
      </div>

      <Show when={custom()}>
        <div class="box" style="margin-top: 24px">
          <button class="row act" onClick={() => setSettings({ audio: undefined })}>Back to defaults</button>
        </div>
      </Show>
    </Page>
  );
}
