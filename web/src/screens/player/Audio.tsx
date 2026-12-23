// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, createSignal, createEffect } from 'solid-js';
import { current, rate, setRate, sleepAt, sleepIn, refreshAudio } from '../../player';
import { soundEffective, setShowSound, saveSpeed, type SoundKey } from './sound';
import { recheckDownloads } from '../../downloads';
import { Switch } from '../../ui/Switch';
import { t, type PlainKey } from '../../i18n';
import { mins, speed } from '../../i18n/fmt';

const SPEEDS = [1, 1.1, 1.2, 1.5, 2];
// The sleep choices by id; the id is also the state (a label would change with the language).
type Sleep = 'off' | '15' | '30' | 'chapter';
const SLEEP: [Sleep, number | 'chapter' | null][] = [['off', null], ['15', 15], ['30', 30], ['chapter', 'chapter']];
const sleepLabel = (id: Sleep) => (id === 'off' ? t('player.audio.sleep.off') : id === 'chapter' ? t('player.audio.sleep.chapter') : mins(Number(id)));
const ROWS: { key: SoundKey; label: PlainKey; note: PlainKey }[] = [
  { key: 'sound_processing', label: 'player.audio.processing', note: 'player.audio.processing.note' },
  { key: 'skip_silences', label: 'player.audio.skipSilences', note: 'player.audio.skipSilences.note' },
];
// The Settings switch in the player's colours.
const SWITCH_VARS = '--accent: var(--p-accent); --knob-on: var(--p-on); --soft2: color-mix(in srgb, var(--p-ink) 22%, transparent); --card: #fff';

// Which sleep choice set the timer (a time alone does not say 15 or 30 minutes).
const [sleepChoice, setSleepChoice] = createSignal<Sleep>('off');

const LBL = 'font-size: 12px; font-weight: 700; letter-spacing: 1px; text-transform: uppercase; color: var(--p-faint); margin: 22px 4px 10px';
const PILLS = 'display: flex; gap: 6px; padding: 4px; border-radius: 26px; background: color-mix(in srgb, var(--p-ink) 10%, transparent)';
const pill = (on: boolean) => `height: 44px; border-radius: 22px; border: 0; font: inherit; font-size: 15px; font-weight: 600; cursor: pointer; flex: 1; min-width: 0; padding: 0; background: ${on ? 'var(--p-accent)' : 'transparent'}; color: ${on ? 'var(--p-on)' : 'var(--p-ink)'}`;

// Sound: speed, Sound processing and Skip silences (per show), and sleep. design canvas Audio
export function Audio() {
  const showId = () => current()?.show_id ?? 0;
  createEffect(() => ({ s: sleepAt(), choice: sleepChoice() }), ({ s, choice }, prev) => {
    if (prev && prev.s === s) return; // only when the timer changes
    if (s === null) setSleepChoice('off');
    else if (s === 'chapter') setSleepChoice('chapter');
    else if (choice === 'off' || choice === 'chapter') setSleepChoice(s - Date.now() <= 15 * 60000 ? '15' : '30'); // set elsewhere
  });

  const pickSpeed = (r: number) => {
    setRate(r);
    if (showId()) saveSpeed(showId(), r).catch(() => {});
  };
  const pickSleep = (id: Sleep, v: number | 'chapter' | null) => {
    setSleepChoice(sleepIn(v) === null ? 'off' : id);
  };
  const flip = async (key: SoundKey, v: boolean) => {
    if (!showId()) return;
    try {
      await setShowSound(showId(), key, v);
      if (key === 'sound_processing') { void refreshAudio(); recheckDownloads(); }
    } catch { /* the switch goes back by itself */ }
  };

  return (
    <div class="hs" style="position: absolute; top: calc(62px + var(--safe-top)); left: 0; right: 0; bottom: calc(var(--p-ctl) + var(--safe-bottom)); overflow-y: auto; padding: 0 16px 20px">
      <div style={LBL}>{t('player.audio.speed')}</div>
      <div style={PILLS}>
        <For each={SPEEDS}>
          {(r) => { const on = () => Math.abs(rate() - r) < 0.001; return <button onClick={() => pickSpeed(r)} aria-pressed={on() ? 'true' : 'false'} style={pill(on())}>{speed(r)}</button>; }}
        </For>
      </div>

      <div style={LBL}>{t('player.audio.cleanup')}</div>
      <div style={`border-radius: 22px; overflow: hidden; background: color-mix(in srgb, var(--p-ink) 10%, transparent); ${SWITCH_VARS}`}>
        <For each={ROWS}>
          {(r, i) => (
            <div style={`display: flex; align-items: center; gap: 12px; min-height: 64px; padding: 10px 14px 10px 16px; border-top: ${i() ? '1px solid color-mix(in srgb, var(--p-ink) 12%, transparent)' : '0'}`}>
              <div style="flex: 1; min-width: 0">
                <div style="font-size: 16px; font-weight: 600; color: var(--p-ink)">{t(r.label)}</div>
                <div style="font-size: 13px; color: var(--p-sub); margin-top: 2px">{t(r.note)}</div>
              </div>
              <Switch label={t(r.label)} on={soundEffective(showId(), r.key)} onChange={(v) => flip(r.key, v)} />
            </div>
          )}
        </For>
      </div>

      <div style={LBL}>{t('player.audio.sleep')}</div>
      <div style={PILLS}>
        <For each={SLEEP}>
          {([id, v]) => { const on = () => sleepChoice() === id; return <button onClick={() => pickSleep(id, v)} aria-pressed={on() ? 'true' : 'false'} style={pill(on())}>{sleepLabel(id)}</button>; }}
        </For>
      </div>
    </div>
  );
}
