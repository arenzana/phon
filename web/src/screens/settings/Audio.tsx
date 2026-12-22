// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show } from 'solid-js';
import { Group, Page, SelectRow, SubHeader, SwitchRow, setSettings, settings } from './parts';
import { t } from '../../i18n';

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
      <SubHeader title={t('settings.audio.title')} />

      <Group>{t('settings.audio.group.voice')}</Group>
      <div class="box">
        <SwitchRow label={t('settings.audio.clarity')} on={a().clarity} onChange={(v) => set({ clarity: v })} />
        <SwitchRow label={t('settings.audio.deess')} on={a().deess} onChange={(v) => set({ deess: v })} />
        <SwitchRow label={t('settings.audio.compress')} on={a().compress} onChange={(v) => set({ compress: v })} />
        <SwitchRow label={t('settings.audio.trim')} on={a().trim} onChange={(v) => set({ trim: v })} />
      </div>

      <Group>{t('settings.audio.group.noise')}</Group>
      <div class="box">
        <SelectRow label={t('settings.audio.denoise')} value={a().denoise || 'off'} onChange={(v) => set({ denoise: v })}
          options={[{ value: 'off', label: t('settings.audio.off') }, { value: 'afftdn', label: t('settings.audio.denoise.standard') }, { value: 'rnnoise', label: t('settings.audio.denoise.strong') }]} />
        <SelectRow label={t('settings.audio.hum')} value={a().hum || 'off'} onChange={(v) => set({ hum: v })}
          options={[{ value: 'off', label: t('settings.audio.off') }, { value: 'auto', label: t('settings.audio.hum.auto') }, { value: '50', label: t('settings.audio.hum.hz', { n: 50 }) }, { value: '60', label: t('settings.audio.hum.hz', { n: 60 }) }]} />
        <SelectRow label={t('settings.audio.rumble')} value={a().rumble} onChange={(v) => set({ rumble: v })}
          options={[0, 60, 80, 100, 120, 150].map((n) => ({ value: n, label: n ? t('settings.audio.rumble.below', { n }) : t('settings.audio.off') }))} />
      </div>

      <Group>{t('settings.audio.group.output')}</Group>
      <div class="box">
        <SelectRow label={t('settings.audio.loudness')} value={a().loudness} onChange={(v) => set({ loudness: v })}
          options={[0, -14, -16, -19, -23].map((n) => ({ value: n, label: n ? t('settings.audio.loudness.lufs', { n }) : t('settings.audio.loudness.none') }))} />
        <SwitchRow label={t('settings.audio.mono')} on={a().mono} onChange={(v) => set({ mono: v })} />
        <SelectRow label={t('settings.audio.format')} value={`${a().codec}/${a().bitrate}`} onChange={(v) => { const [codec, bitrate] = v.split('/'); set({ codec, bitrate }); }}
          options={FORMATS.map((f) => { const [c, b] = f.split('/'); return { value: f, label: t('settings.audio.format.value', { codec: c === 'aac' ? 'AAC' : 'Opus', n: parseInt(b, 10) }) }; })} />
      </div>

      <Show when={custom()}>
        <div class="box" style="margin-top: 24px">
          <button class="row act" onClick={() => setSettings({ audio: undefined })}>{t('settings.audio.reset')}</button>
        </div>
      </Show>
    </Page>
  );
}
