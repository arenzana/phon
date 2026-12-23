// SPDX-License-Identifier: AGPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { profanitySpans, spanAt, nextStart, modeOf, treatment, toneCapableFor, toneAmplitude, JOIN_GAP } from './bleep';

const IPHONE = 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1';
const IPAD = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15';
const ANDROID = 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Mobile Safari/537.36';
const DESKTOP = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36';

describe('bleep span planner', () => {
  it('keeps only profanity spans, sorted', () => {
    expect(profanitySpans([
      { kind: 'profanity', start: 20, end: 20.5 },
      { kind: 'wake', start: 5, end: 5.6 },
      { kind: 'profanity', start: 3, end: 3.4 },
    ])).toEqual([[3, 3.4], [20, 20.5]]);
    expect(profanitySpans(null)).toEqual([]);
    expect(profanitySpans([{ kind: 'profanity', start: 2, end: 1 }, { kind: 'profanity', start: NaN, end: 3 } as any])).toEqual([]);
  });

  it('joins spans closer than 20 ms, not further', () => {
    expect(JOIN_GAP).toBe(0.02);
    expect(profanitySpans([{ kind: 'profanity', start: 1, end: 1.5 }, { kind: 'profanity', start: 1.51, end: 2 }])).toEqual([[1, 2]]);
    expect(profanitySpans([{ kind: 'profanity', start: 1, end: 1.5 }, { kind: 'profanity', start: 1.53, end: 2 }])).toEqual([[1, 1.5], [1.53, 2]]);
    expect(profanitySpans([{ kind: 'profanity', start: 1, end: 3 }, { kind: 'profanity', start: 1.5, end: 2 }])).toEqual([[1, 3]]);
  });

  it('finds the span playback is in, and the next one', () => {
    const s = profanitySpans([{ kind: 'profanity', start: 10, end: 10.6 }, { kind: 'profanity', start: 30, end: 30.4 }]);
    expect(spanAt(9.99, s)).toBeNull();
    expect(spanAt(10, s)).toEqual([10, 10.6]);
    expect(spanAt(10.6, s)).toBeNull(); // the end is out: unmute exactly there
    expect(spanAt(30.2, s)).toEqual([30, 30.4]);
    expect(nextStart(0, s)).toEqual([10, 10.6]);
    expect(nextStart(10.2, s)).toEqual([30, 30.4]);
    expect(nextStart(31, s)).toBeNull();
  });
});

describe('bleep treatment', () => {
  it('mutes on every platform; the tone only for bleep where Web Audio is usable', () => {
    expect(treatment('off', true)).toEqual({ mute: false, tone: false });
    expect(treatment('mute', true)).toEqual({ mute: true, tone: false });
    expect(treatment('bleep', true)).toEqual({ mute: true, tone: true });
    expect(treatment('bleep', false)).toEqual({ mute: true, tone: false }); // iOS, or no Web Audio: mute only
    expect(modeOf('bleep')).toBe('bleep');
    expect(modeOf('nonsense')).toBe('off');
    expect(modeOf(undefined)).toBe('off');
  });

  it('offers the tone on desktop and Android, never on iOS or iPadOS or without Web Audio', () => {
    expect(toneCapableFor(DESKTOP, 0, true)).toBe(true);
    expect(toneCapableFor(ANDROID, 5, true)).toBe(true);
    expect(toneCapableFor(IPHONE, 5, true)).toBe(false);
    expect(toneCapableFor(IPAD, 5, true)).toBe(false); // iPadOS says Macintosh, with touch
    expect(toneCapableFor(DESKTOP, 0, false)).toBe(false);
  });

  it('puts the tone 6 dB under the loudness', () => {
    // a full-scale 1 kHz sine is about -3.01 LUFS: at -16 LUFS the tone is -22 LUFS, amplitude 10^(-18.99/20)
    expect(toneAmplitude(-16)).toBeCloseTo(Math.pow(10, -18.99 / 20), 6);
    expect(toneAmplitude(-10) / toneAmplitude(-16)).toBeCloseTo(2, 1); // +6 dB is twice the amplitude
    expect(toneAmplitude(NaN)).toBeCloseTo(toneAmplitude(-16), 9); // unknown loudness: the standard target
    expect(toneAmplitude(20)).toBe(0.5);
  });
});
