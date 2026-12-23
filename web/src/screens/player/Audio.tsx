// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, createSignal, createEffect } from 'solid-js';
import { current, rate, setRate, sleepAt, sleepIn, refreshAudio } from '../../player';
import { FX, effective, setFx, saveSpeed, type Fx } from './cleanup';

const SPEEDS: [string, number][] = [['1×', 1], ['1.1×', 1.1], ['1.2×', 1.2], ['1.5×', 1.5], ['2×', 2]];
const SLEEP: [string, number | 'chapter' | null][] = [['Off', null], ['15 m', 15], ['30 m', 30], ['Chapter', 'chapter']];
const TILES: { id: Fx; label: string; d: string }[] = [
  { id: 'voice', label: 'Voice boost', d: 'M12 3a3 3 0 0 1 3 3v5a3 3 0 0 1-6 0V6a3 3 0 0 1 3-3zM5.5 11a6.5 6.5 0 0 0 13 0M12 17.5V21' },
  { id: 'hum', label: 'Remove hum', d: 'M3 12c2-4 4-4 6 0s4 4 6 0 4-4 6 0M4 4l16 16' },
  { id: 'bass', label: 'Less bass', d: 'M4 8h16M4 12h10M4 16h5' },
  { id: 'level', label: 'Even volume', d: 'M5 20V10M10 20V6M15 20V10M20 20V6M3 13h4M8 9h4M13 13h4M18 9h4' },
  { id: 'silence', label: 'Trim silence', d: 'M4 12h3M17 12h3M9 7v10M15 7v10M12 10v4' },
  { id: 'mono', label: 'Mono', d: 'M12 21a9 9 0 1 0 0-18a9 9 0 1 0 0 18zM12 3v18' },
];

// Which sleep choice set the timer (a time alone does not say 15 or 30 minutes).
const [sleepChoice, setSleepChoice] = createSignal('Off');

const LBL = 'font-size: 12px; font-weight: 700; letter-spacing: 1px; text-transform: uppercase; color: var(--p-faint); margin: 22px 4px 10px';
const PILLS = 'display: flex; gap: 6px; padding: 4px; border-radius: 26px; background: color-mix(in srgb, var(--p-ink) 10%, transparent)';
const pill = (on: boolean) => `height: 44px; border-radius: 22px; border: 0; font: inherit; font-size: 15px; font-weight: 600; cursor: pointer; flex: 1; min-width: 0; padding: 0; background: ${on ? 'var(--p-accent)' : 'transparent'}; color: ${on ? 'var(--p-on)' : 'var(--p-ink)'}`;

// Sound: speed, clean-up and sleep. design canvas Audio
export function Audio() {
  const showId = () => current()?.show_id ?? 0;
  const settings = () => effective(showId());
  createEffect(() => ({ s: sleepAt(), choice: sleepChoice() }), ({ s, choice }, prev) => {
    if (prev && prev.s === s) return; // only when the timer changes
    if (s === null) setSleepChoice('Off');
    else if (s === 'chapter') setSleepChoice('Chapter');
    else if (choice === 'Off' || choice === 'Chapter') setSleepChoice(s - Date.now() <= 15 * 60000 ? '15 m' : '30 m'); // set elsewhere
  });

  const pickSpeed = (r: number) => {
    setRate(r);
    if (showId()) saveSpeed(showId(), r).catch(() => {});
  };
  const pickSleep = (label: string, v: number | 'chapter' | null) => {
    setSleepChoice(sleepIn(v) === null ? 'Off' : label);
  };
  const flip = async (fx: Fx) => {
    if (!showId()) return;
    try { await setFx(showId(), fx, !FX[fx].on(settings())); refreshAudio(); } catch { /* the tile goes back by itself */ }
  };

  return (
    <div class="hs" style="position: absolute; top: calc(62px + var(--safe-top)); left: 0; right: 0; bottom: calc(var(--p-ctl) + var(--safe-bottom)); overflow-y: auto; padding: 0 16px 20px">
      <div style={LBL}>Speed</div>
      <div style={PILLS}>
        <For each={SPEEDS}>
          {([label, r]) => { const on = () => Math.abs(rate() - r) < 0.001; return <button onClick={() => pickSpeed(r)} aria-pressed={on() ? 'true' : 'false'} style={pill(on())}>{label}</button>; }}
        </For>
      </div>

      <div style={LBL}>Clean-up</div>
      <div style="display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px">
        <For each={TILES}>
          {(f) => {
            const on = () => FX[f.id].on(settings());
            return (
              <button onClick={() => flip(f.id)} aria-pressed={on() ? 'true' : 'false'}
                style={`text-align: left; border: 0; cursor: pointer; font: inherit; color: ${on() ? 'var(--p-on)' : 'var(--p-ink)'}; background: ${on() ? 'var(--p-accent)' : 'color-mix(in srgb, var(--p-ink) 10%, transparent)'}; border-radius: 22px; padding: 14px; min-height: 96px; display: flex; flex-direction: column; justify-content: space-between`}>
                <svg style="width: 26px; height: 26px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d={f.d}></path></svg>
                <span style="font-size: 15px; font-weight: 600; margin-top: 10px">{f.label}</span>
              </button>
            );
          }}
        </For>
      </div>

      <div style={LBL}>Sleep</div>
      <div style={PILLS}>
        <For each={SLEEP}>
          {([label, v]) => { const on = () => sleepChoice() === label; return <button onClick={() => pickSleep(label, v)} aria-pressed={on() ? 'true' : 'false'} style={pill(on())}>{label}</button>; }}
        </For>
      </div>
    </div>
  );
}
