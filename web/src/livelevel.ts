// SPDX-License-Identifier: AGPL-3.0-or-later
// The live layer of waveform A: the playing audio's level,
// metered with a Web Audio AnalyserNode and smoothed (short attack, longer
// release) so the hairlines around the playhead breathe rather than jitter.
//
// Routing an <audio> element through Web Audio cannot be undone, and on iOS
// and iPadOS Safari (and the installed app) audio routed that way stops when
// the screen locks or the app goes to the background. So the meter only
// attaches on desktop browsers (a fine pointer, not iOS), only without
// Reduce Motion, and only once the AudioContext is confirmed running, inside
// the tap that starts playback. Anywhere else the waveform stays static.
// Battery saving also keeps it static: browsers expose no low-power
// flag, so where the Battery Status API exists, discharging at 20% or less
// counts as saving; elsewhere Reduce Motion is the only signal.
//
// This module must not import player.ts (player.ts imports it).
import { createSignal } from 'solid-js';
import { onReduceMotion, reduceMotion } from './motion';

const FPS = 30, ATTACK = 0.06, RELEASE = 0.45, PAUSE_SETTLE = 0.25, REF_TAU = 6; // seconds

const [level, setLevel] = createSignal(0); // ~1 at the episode's usual loudness, 0 when silent or paused
const [clock, setClock] = createSignal(0);  // seconds, for the ripple's slow drift
export { level, clock };

const iOS = /iP(hone|ad|od)/.test(navigator.userAgent) || (navigator.userAgent.includes('Macintosh') && navigator.maxTouchPoints > 1);
const desktop = !iOS && matchMedia('(pointer: fine)').matches && !/Android/i.test(navigator.userAgent);

let ctx: AudioContext | null = null, analyser: AnalyserNode | null = null, buf: Float32Array<ArrayBuffer> | null = null;
let attaching = false, routed = false;
let isPlaying: () => boolean = () => false;
const visible = new Set<object>(); // waveforms on screen
let raf = 0, last = 0, smooth = 0, ref = 0;

// Battery saving, as far as the browser tells (Battery Status API, Chromium only).
let lowBattery = false;
void (navigator as any).getBattery?.().then((b: any) => {
  const check = () => {
    lowBattery = !b.charging && b.level <= 0.2;
    if (lowBattery) { smooth = 0; setLevel(0); }
    kick();
  };
  check();
  b.addEventListener('chargingchange', check);
  b.addEventListener('levelchange', check);
}).catch(() => {});

const still = () => reduceMotion() || lowBattery;
/** Reduce motion (in-app or system) or low battery (the Battery API's 20% rule): decorative motion stays still. */
export const motionStill = still;
// The same, as last seen, for the frame loop and kick(), which run outside the
// reactive graph (and from effects): kept up to date by onReduceMotion below.
let reducedNow = reduceMotion();
const stillNow = () => reducedNow || lowBattery;

/** Whether the live layer can run here at all. */
export const liveCapable = () => desktop && !still();

/** Call inside the tap that starts playback, with the player's elements. */
export function attachMeter(els: HTMLAudioElement[], playing: () => boolean) {
  isPlaying = playing;
  if (routed || attaching || !liveCapable()) return;
  const AC = window.AudioContext ?? (window as any).webkitAudioContext;
  if (!AC) return;
  attaching = true;
  try { ctx = new AC(); } catch { attaching = false; return; }
  const c = ctx!;
  // Route only once the context runs: a suspended context would silence the audio.
  // Outside a tap resume() can stay pending: give up after a second and try at the next tap.
  void Promise.race([c.resume().catch(() => {}), new Promise((r) => setTimeout(r, 1000))]).then(() => {
    attaching = false;
    if (c.state !== 'running' || routed) { if (!routed) { void c.close().catch(() => {}); ctx = null; } return; }
    try {
      analyser = c.createAnalyser();
      analyser.fftSize = 1024;
      buf = new Float32Array(analyser.fftSize);
      for (const el of els) c.createMediaElementSource(el).connect(analyser);
      analyser.connect(c.destination);
      routed = true;
      // If the browser suspends it later, bring it back so the audio keeps playing.
      c.onstatechange = () => { if (c.state === 'suspended') void c.resume().catch(() => {}); };
      kick();
    } catch { /* already routed elsewhere, or not allowed: stay static */ }
  });
}

/** The player calls this on play/pause, so the loop starts or settles. */
export function kick() { if (!raf && running()) raf = requestAnimationFrame(frame); }

/** A waveform tells whether it is on screen. */
export function setVisible(key: object, on: boolean) { if (on) visible.add(key); else visible.delete(key); kick(); }

function running() { return routed && !stillNow() && !document.hidden && visible.size > 0 && (isPlaying() || smooth > 0.005); }

function frame(now: number) {
  raf = 0;
  if (!running()) { if (smooth !== 0 && (stillNow() || !isPlaying())) { smooth = 0; setLevel(0); } return; }
  raf = requestAnimationFrame(frame);
  if (now - last < 1000 / FPS - 2) return; // 30 fps at most
  const dt = Math.min(0.1, (now - last) / 1000 || 1 / FPS);
  last = now;
  let target = 0;
  if (isPlaying() && analyser && buf) {
    if (ctx?.state === 'suspended') void ctx.resume().catch(() => {});
    analyser.getFloatTimeDomainData(buf);
    let s = 0;
    for (let i = 0; i < buf.length; i++) s += buf[i] * buf[i];
    const rms = Math.sqrt(s / buf.length);
    // The level relative to a slow running average: about 1 for usual talk.
    ref = ref ? ref + (rms - ref) * (1 - Math.exp(-dt / REF_TAU)) : rms;
    target = ref > 1e-4 ? Math.min(2, rms / ref) : 0;
  }
  const tau = !isPlaying() ? PAUSE_SETTLE : target > smooth ? ATTACK : RELEASE;
  smooth += (target - smooth) * (1 - Math.exp(-dt / tau));
  if (!isPlaying() && smooth < 0.005) smooth = 0;
  setLevel(smooth);
  setClock(now / 1000);
}

document.addEventListener('visibilitychange', kick);
onReduceMotion((on) => { reducedNow = on; if (on) { smooth = 0; setLevel(0); } kick(); });
