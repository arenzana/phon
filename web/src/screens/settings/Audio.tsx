// SPDX-License-Identifier: AGPL-3.0-or-later
import { Page, SubHeader, SwitchRow, failed } from './parts';
import { soundDefault, setSoundDefault, type SoundKey } from '../player/sound';
import { t } from '../../i18n';

// Settings › Sound: the defaults for Sound processing and Skip silences
// (settings.sound_processing, settings.skip_silences). Each show can have its
// own value, on its page or in the player's Sound panel.
export function AudioSettings() {
  const set = (key: SoundKey, v: boolean) => setSoundDefault(key, v).catch((e) => failed(e));
  return (
    <Page>
      <SubHeader title={t('settings.audio.title')} />
      <div class="box" style="margin-top: 24px">
        <SwitchRow label={t('settings.audio.processing')} on={soundDefault('sound_processing')} onChange={(v) => set('sound_processing', v)} />
      </div>
      <p class="foot">{t('settings.audio.processing.note')}</p>
      <div class="box">
        <SwitchRow label={t('settings.audio.skipSilences')} on={soundDefault('skip_silences')} onChange={(v) => set('skip_silences', v)} />
      </div>
      <p class="foot">{t('settings.audio.skipSilences.note')}</p>
    </Page>
  );
}
