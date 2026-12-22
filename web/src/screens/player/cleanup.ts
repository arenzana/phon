// SPDX-License-Identifier: AGPL-3.0-or-later
import { me, library, setLibrary, updateMe, patchSettings } from '../../state';
import { patch } from '../../api';

// The six clean-up tiles of design canvas Audio mapped onto the server's
// render settings (internal/render/settings.go). The server layers them:
// defaults, then the user's settings.audio, then the show's override, each
// field by field. The artboard's starting state (voice, hum and level on) is
// the server's default preset.

export type Fx = 'voice' | 'hum' | 'bass' | 'level' | 'silence' | 'mono';
type Settings = Record<string, any>;

/** render.DefaultSettings() */
const DEFAULTS: Settings = { hum: 'auto', rumble: 80, denoise: 'afftdn', clarity: true, deess: true, compress: false, mono: false, trim: false, loudness: -16 };

const obj = (v: unknown): Settings => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Settings) : {});

// Off means off (docs/api.md "Player tiles"): with all six off nothing is
// processed and the server serves the original. The tiles own every field:
// voice the de-noiser, voice EQ, de-esser and the gentle 80 Hz high-pass;
// bass the stronger 150 Hz cut; level the loudness target and the compressor.
export const FX: Record<Fx, { on: (s: Settings) => boolean; set: (on: boolean, s: Settings) => Settings }> = {
  voice: {
    on: (s) => (!!s.denoise && s.denoise !== 'off') || !!s.clarity || !!s.deess,
    set: (on, s) => on
      ? { denoise: 'afftdn', clarity: true, deess: true, rumble: Math.max(Number(s.rumble) || 0, 80) }
      : { denoise: 'off', clarity: false, deess: false, rumble: Number(s.rumble) >= 120 ? Number(s.rumble) : 0 },
  },
  hum: { on: (s) => !!s.hum && s.hum !== 'off', set: (on) => ({ hum: on ? 'auto' : 'off' }) },
  bass: {
    on: (s) => Number(s.rumble) >= 120,
    set: (on, s) => ({ rumble: on ? 150 : FX.voice.on(s) ? 80 : 0 }),
  },
  level: { on: (s) => Number(s.loudness) !== 0 || !!s.compress, set: (on) => (on ? { loudness: -16 } : { loudness: 0, compress: false }) },
  silence: { on: (s) => !!s.trim, set: (on) => ({ trim: on }) },
  mono: { on: (s) => !!s.mono, set: (on) => ({ mono: on }) },
};

const showOf = (showId: number) => library().find((s) => s.id === showId);

/** The settings the server will render this show with. */
export const effective = (showId: number): Settings => ({ ...DEFAULTS, ...obj(me()?.settings?.audio), ...obj(showOf(showId)?.audio) });

/**
 * Changes one clean-up option. Like speed, it is remembered per show (the
 * show's audio override); for an episode of a show the user does not follow,
 * it goes to the user's default instead.
 */
export async function setFx(showId: number, fx: Fx, on: boolean) {
  const change = FX[fx].set(on, effective(showId));
  const sh = showOf(showId);
  if (sh) {
    const before = sh.audio ?? null;
    const next = { ...obj(before), ...change };
    setLibrary((list) => list.map((s) => (s.id === showId ? { ...s, audio: next } : s)));
    try { await patch(`/api/shows/${showId}`, { audio: next }); }
    catch (e) { setLibrary((list) => list.map((s) => (s.id === showId ? { ...s, audio: before } : s))); throw e; }
  } else {
    await patchSettings({ audio: change });
  }
}

/** Speed, remembered per show (the engine reads settings.speeds[showId]). */
export function saveSpeed(showId: number, r: number) {
  return patchSettings({ speeds: { [showId]: r } });
}
