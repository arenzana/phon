// SPDX-License-Identifier: AGPL-3.0-or-later
// The clip editor: design canvas ClipEditor, used by the phone sheet and
// the desktop popover. A zoomed window around the clip (waveform A hairlines),
// veils outside it, two handles (drag, or arrow keys ±1 s), ±5 s nudges, the
// length, and the clip's sentences (or a note that there is no transcript).
import { For, Show, createMemo, createSignal } from 'solid-js';
import { chapterAt, chapters, position } from '../player';
import { peaks } from '../waveform';
import { Waveform } from './Waveform';
import { MAX, MIN, NUDGE, canNudge, dragTo, inClip, lengthLabel, mmss, nudge, zoom, type Clip, type Edge } from '../clip';
import type { ClipSession } from '../clipshare';
import { t } from '../i18n';
import { secs } from '../i18n/fmt';

// A server-numbered speaker ("Speaker 2", the server's or the publisher's label, matched as data) shows its number.
const initials = (name: string) => /^Speaker \d+$/.test(name) ? name.slice(name.lastIndexOf(' ') + 1) : name.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0]).join('').toUpperCase();

/** The episode's peaks between two times, resampled to n points (the 480
 *  analysis points are coarse for a 150 s window: interpolated). */
function zoomPeaks(all: number[], from: number, to: number, duration: number, n = 120): number[] {
  if (all.length < 2 || duration <= 0) return [];
  const out: number[] = [];
  for (let i = 0; i < n; i++) {
    const f = ((from + ((to - from) * i) / (n - 1)) / duration) * (all.length - 1);
    const a = Math.max(0, Math.min(all.length - 1, Math.floor(f))), b = Math.min(all.length - 1, a + 1), k = f - a;
    out.push(all[a] * (1 - k) + all[b] * k);
  }
  return out;
}

export function ClipEditor(p: { s: ClipSession; clip: () => Clip; setClip: (c: Clip) => void; w: number; clamp: number; previewing: () => boolean; ink: string }) {
  const dur = () => p.s.duration;
  // The window stays put while a handle is dragged, so the handle stays under the finger.
  const [frozen, setFrozen] = createSignal<{ from: number; to: number } | null>(null);
  const win = createMemo(() => frozen() ?? zoom(p.clip(), dur()));
  const pct = (t: number) => ((t - win().from) / (win().to - win().from)) * 100;
  const len = () => p.clip().end - p.clip().start;
  const zp = createMemo(() => zoomPeaks(peaks(), win().from, win().to, dur()));
  const sel = createMemo(() => inClip(p.clip(), p.s.sents));
  const has = () => p.s.sents.length > 0;
  const ch = createMemo(() => {
    const c = chapterAt(p.clip().start);
    if (!c) return '';
    const n = chapters().findIndex((x) => x.id === c.id) + 1;
    return t('share.clip.chapter', { n, title: c.title });
  });

  let track!: HTMLDivElement;
  const timeAt = (x: number) => { const r = track.getBoundingClientRect(); return win().from + ((x - r.left) / Math.max(1, r.width)) * (win().to - win().from); };
  const handle = (edge: Edge) => {
    const label = () => (edge === 'start' ? t('share.clip.a11y.start') : t('share.clip.a11y.end'));
    const value = () => (edge === 'start' ? p.clip().start : p.clip().end);
    const down = (e: PointerEvent) => {
      e.preventDefault();
      try { (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId); } catch { /* */ }
      setFrozen(win());
    };
    const move = (e: PointerEvent) => { if (frozen()) p.setClip(dragTo(p.clip(), edge, timeAt(e.clientX), dur(), p.s.sents)); };
    const up = () => setFrozen(null);
    const key = (e: KeyboardEvent) => {
      const d = e.key === 'ArrowLeft' || e.key === 'ArrowDown' ? -1 : e.key === 'ArrowRight' || e.key === 'ArrowUp' ? 1 : 0;
      if (!d) return;
      e.preventDefault();
      p.setClip(dragTo(p.clip(), edge, value() + d, dur())); // keys move by a second, no snapping
    };
    return (
      <div style={`position: absolute; top: 0; left: calc(${pct(value())}% - 22px); width: 44px; height: 112px; display: flex; justify-content: center`}>
        <button role="slider" aria-label={label()} aria-valuemin={0} aria-valuemax={Math.round(dur())} aria-valuenow={Math.round(value())}
          aria-valuetext={t('share.clip.a11y.handleValue', { handle: label(), time: mmss(value()) })} onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={up} onKeyDown={key}
          style="width: 44px; height: 112px; border: 0; padding: 0; background: none; cursor: ew-resize; display: flex; justify-content: center; align-items: center; touch-action: none">
          <span style="width: 14px; height: 100px; border-radius: 7px; background: var(--c-accent); display: flex; align-items: center; justify-content: center; box-shadow: 0 2px 6px rgba(0,0,0,0.18)"><span style="width: 2px; height: 22px; border-radius: 1px; background: var(--c-on)" /></span>
        </button>
      </div>
    );
  };
  const nudgeBtn = (edge: Edge, d: number, label: string, text: string) => {
    const ok = () => canNudge(p.clip(), edge, d, dur());
    return (
      <button onClick={() => p.setClip(nudge(p.clip(), edge, d, dur()))} aria-label={label} aria-disabled={!ok() ? 'true' : 'false'}
        style={`height: 40px; min-width: 52px; padding: 0 10px; border-radius: 20px; border: 0; background: var(--soft); color: var(--ink); font: inherit; font-size: 14px; font-weight: 600; cursor: ${ok() ? 'pointer' : 'default'}; opacity: ${ok() ? 1 : 0.4}`}>{text}</button>
    );
  };

  return (
    <div style={`width: 100%; max-width: ${p.w}px; font-family: var(--sans); color: var(--ink)`}>
      <div style="display: flex; align-items: center; justify-content: space-between; gap: 8px; font-size: 12px; color: var(--sub); font-variant-numeric: tabular-nums; height: 18px">
        <span>{mmss(win().from)}</span>
        <Show when={ch()}>
          <span class="ellipsis" style="display: flex; align-items: center; gap: 6px; font-weight: 600; min-width: 0"><svg style="width: 12px; height: 12px; flex-shrink: 0" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M4 6h16M4 12h10M4 18h13" /></svg><span class="ellipsis">{ch()}</span></span>
        </Show>
        <span>{mmss(win().to)}</span>
      </div>

      <div style="position: relative; height: 112px; margin-top: 6px">
        <div ref={track} style="position: absolute; left: 0; right: 0; top: 10px; height: 92px; border-radius: 14px; background: var(--soft); overflow: hidden">
          <div aria-hidden="true" style="position: absolute; left: 0; right: 0; top: 0">
            <Waveform peaks={zp} progress={() => 1} w={p.w} h={92} lines={6} gap={3} ink={p.ink} head="transparent" played={0.62} unplayed={0.62} live={false} />
          </div>
          <div aria-hidden="true" style={`position: absolute; left: 0; top: 0; bottom: 0; width: ${Math.max(0, pct(p.clip().start))}%; background: var(--c-veil)`} />
          <div aria-hidden="true" style={`position: absolute; right: 0; top: 0; bottom: 0; width: ${Math.max(0, 100 - pct(p.clip().end))}%; background: var(--c-veil)`} />
          <div aria-hidden="true" style={`position: absolute; top: 0; bottom: 0; left: ${pct(p.clip().start)}%; width: ${pct(p.clip().end) - pct(p.clip().start)}%; background: color-mix(in srgb, var(--c-accent) 9%, transparent); box-shadow: inset 0 2px 0 var(--c-accent), inset 0 -2px 0 var(--c-accent)`} />
          <Show when={p.previewing()}>
            <div aria-hidden="true" style={`position: absolute; top: 8px; bottom: 8px; left: ${pct(Math.min(p.clip().end, Math.max(p.clip().start, position())))}%; width: 1.5px; border-radius: 1px; background: var(--c-accent)`} />
          </Show>
        </div>
        {handle('start')}
        {handle('end')}
      </div>

      <div style="display: flex; align-items: center; justify-content: space-between; margin-top: 10px">
        <div style="display: flex; flex-direction: column; gap: 4px">
          <span style="font-size: 12px; color: var(--sub); font-variant-numeric: tabular-nums">{t('share.clip.startAt', { time: mmss(p.clip().start) })}</span>
          <div style="display: flex; gap: 6px">{nudgeBtn('start', -NUDGE, t('share.clip.a11y.startEarlier', { n: NUDGE }), '−' + secs(NUDGE))}{nudgeBtn('start', NUDGE, t('share.clip.a11y.startLater', { n: NUDGE }), '+' + secs(NUDGE))}</div>
        </div>
        <div style="text-align: center" aria-live="polite">
          <div style="font-family: var(--serif); font-size: 28px; font-weight: 600; line-height: 1; font-variant-numeric: tabular-nums">{lengthLabel(len())}</div>
          <div style="font-size: 11px; color: var(--faint); margin-top: 4px">{t('share.clip.limits', { min: secs(MIN), max: mmss(MAX) })}</div>
        </div>
        <div style="display: flex; flex-direction: column; gap: 4px; align-items: flex-end">
          <span style="font-size: 12px; color: var(--sub); font-variant-numeric: tabular-nums">{t('share.clip.endAt', { time: mmss(p.clip().end) })}</span>
          <div style="display: flex; gap: 6px">{nudgeBtn('end', -NUDGE, t('share.clip.a11y.endEarlier', { n: NUDGE }), '−' + secs(NUDGE))}{nudgeBtn('end', NUDGE, t('share.clip.a11y.endLater', { n: NUDGE }), '+' + secs(NUDGE))}</div>
        </div>
      </div>

      <Show when={has()} fallback={
        <div style="margin-top: 14px; border-radius: 16px; border: 1px dashed var(--soft2); padding: 12px 14px; display: flex; gap: 10px; align-items: flex-start; font-size: 14px; line-height: 1.4; color: var(--sub)">
          <svg style="width: 18px; height: 18px; flex-shrink: 0; margin-top: 1px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4.5 5.5h15v10h-8l-4.5 4v-4H4.5zM4 4l16 16" /></svg>
          <span>{t('share.clip.noTranscript')}</span>
        </div>
      }>
        <div style="margin-top: 14px; border-radius: 16px; background: var(--soft); padding: 12px 14px">
          <div style="display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 6px">
            <span class="ellipsis" style="display: flex; align-items: center; gap: 7px; font-size: 12px; font-weight: 600; color: var(--sub); min-width: 0">
              <Show when={sel()[0]?.speaker}>
                {(name) => <><span aria-hidden="true" style={`width: 18px; height: 18px; border-radius: 9px; font-size: 8px; font-weight: 800; display: flex; align-items: center; justify-content: center; flex-shrink: 0; background: ${p.s.speakers.get(name()) ?? '#F2B37A'}; color: #1B2540`}>{initials(name())}</span><span class="ellipsis">{name()}</span></>}
              </Show>
            </span>
            <span style="font-size: 11px; font-weight: 600; color: var(--sub); display: flex; align-items: center; gap: 4px; flex-shrink: 0"><svg style="width: 12px; height: 12px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12.5l4.5 4.5L19 7.5" /></svg>{t('share.clip.snaps')}</span>
          </div>
          <div style={`font-size: 15px; line-height: 1.42; display: -webkit-box; -webkit-line-clamp: ${p.clamp}; -webkit-box-orient: vertical; overflow: hidden; min-height: ${1.42 * p.clamp}em`}>
            <For each={sel()}>{(s, i) => <>{i() ? ' ' : ''}{s.text}</>}</For>
          </div>
        </div>
      </Show>
    </div>
  );
}
