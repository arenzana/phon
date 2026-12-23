// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, createSignal, createEffect } from 'solid-js';
import { current, rate, setRate, sleepAt, sleepIn, refreshAudio } from '../../player';
import { FX, effective, setFx, saveSpeed, type Fx } from './cleanup';
import { t, type PlainKey } from '../../i18n';
import { mins, speed } from '../../i18n/fmt';

const SPEEDS = [1, 1.1, 1.2, 1.5, 2];
// The sleep choices by id; the id is also the state (a label would change with the language).
type Sleep = 'off' | '15' | '30' | 'chapter';
const SLEEP: [Sleep, number | 'chapter' | null][] = [['off', null], ['15', 15], ['30', 30], ['chapter', 'chapter']];
const sleepLabel = (id: Sleep) => (id === 'off' ? t('player.audio.sleep.off') : id === 'chapter' ? t('player.audio.sleep.chapter') : mins(Number(id)));
const TILES: { id: Fx; label: PlainKey; d: string }[] = [
  { id: 'voice', label: 'player.audio.tile.voice', d: 'M12 3a3 3 0 0 1 3 3v5a3 3 0 0 1-6 0V6a3 3 0 0 1 3-3zM5.5 11a6.5 6.5 0 0 0 13 0M12 17.5V21' },
  { id: 'hum', label: 'player.audio.tile.hum', d: 'M3 12c2-4 4-4 6 0s4 4 6 0 4-4 6 0M4 4l16 16' },
  { id: 'bass', label: 'player.audio.tile.bass', d: 'M4 8h16M4 12h10M4 16h5' },
  { id: 'level', label: 'player.audio.tile.level', d: 'M5 20V10M10 20V6M15 20V10M20 20V6M3 13h4M8 9h4M13 13h4M18 9h4' },
  { id: 'silence', label: 'player.audio.tile.silence', d: 'M4 12h3M17 12h3M9 7v10M15 7v10M12 10v4' },
  { id: 'mono', label: 'player.audio.tile.mono', d: 'M12 21a9 9 0 1 0 0-18a9 9 0 1 0 0 18zM12 3v18' },
];

// Which sleep choice set the timer (a time alone does not say 15 or 30 minutes).
const [sleepChoice, setSleepChoice] = createSignal<Sleep>('off');

const LBL = 'font-size: 12px; font-weight: 700; letter-spacing: 1px; text-transform: uppercase; color: var(--p-faint); margin: 22px 4px 10px';
const PILLS = 'display: flex; gap: 6px; padding: 4px; border-radius: 26px; background: color-mix(in srgb, var(--p-ink) 10%, transparent)';
const pill = (on: boolean) => `height: 44px; border-radius: 22px; border: 0; font: inherit; font-size: 15px; font-weight: 600; cursor: pointer; flex: 1; min-width: 0; padding: 0; background: ${on ? 'var(--p-accent)' : 'transparent'}; color: ${on ? 'var(--p-on)' : 'var(--p-ink)'}`;

// Sound: speed, clean-up and sleep. design canvas Audio
export function Audio() {
  const showId = () => current()?.show_id ?? 0;
  const settings = () => effective(showId());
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
  const flip = async (fx: Fx) => {
    if (!showId()) return;
    try { await setFx(showId(), fx, !FX[fx].on(settings())); refreshAudio(); } catch { /* the tile goes back by itself */ }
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
      <div style="display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px">
        <For each={TILES}>
          {(f) => {
            const on = () => FX[f.id].on(settings());
            return (
              <button onClick={() => flip(f.id)} aria-pressed={on() ? 'true' : 'false'}
                style={`text-align: left; border: 0; cursor: pointer; font: inherit; color: ${on() ? 'var(--p-on)' : 'var(--p-ink)'}; background: ${on() ? 'var(--p-accent)' : 'color-mix(in srgb, var(--p-ink) 10%, transparent)'}; border-radius: 22px; padding: 14px; min-height: 96px; display: flex; flex-direction: column; justify-content: space-between`}>
                <svg style="width: 26px; height: 26px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d={f.d}></path></svg>
                <span style="font-size: 15px; font-weight: 600; margin-top: 10px">{t(f.label)}</span>
              </button>
            );
          }}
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
