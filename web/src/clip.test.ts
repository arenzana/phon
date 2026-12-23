// @vitest-environment happy-dom
import { describe, it, expect } from 'vitest';
import { canNudge, clipName, defaultClip, dragTo, estimate, inClip, lengthLabel, mmss, nudge, sentences, zoom, type Segment } from './clip';

const words = (start: number, text: string, step = 0.5) =>
  text.split(' ').map((w, i) => ({ word: w, start: start + i * step, end: start + i * step + step * 0.9 }));

describe('sentences', () => {
  it('break after words ending a sentence, and on a change of speaker', () => {
    const segs: Segment[] = [
      { start: 0, end: 4, text: '', speaker: 'Ann', words: words(0, 'Hi there. How are you?') },
      { start: 4, end: 6, text: '', speaker: 'Ann', words: words(4, 'I am') },
      { start: 6, end: 8, text: '', speaker: 'Bob', words: words(6, 'Fine thanks.') },
    ];
    const s = sentences(segs);
    expect(s.map((x) => x.text)).toEqual(['Hi there.', 'How are you?', 'I am', 'Fine thanks.']);
    expect(s[1].start).toBe(1);
    expect(s[3].speaker).toBe('Bob');
  });
  it('fall back to segment text, splitting and joining across segments', () => {
    const s = sentences([
      { start: 0, end: 10, text: 'Father, we honor you today. What a joy. It is' },
      { start: 10, end: 14, text: 'always a privilege.' },
    ]);
    expect(s.map((x) => x.text)).toEqual(['Father, we honor you today.', 'What a joy.', 'It is always a privilege.']);
    expect(s[0].start).toBe(0);
    expect(s[2].end).toBe(14);
    expect(s[1].start).toBeGreaterThan(5);
  });
});

describe('default clip', () => {
  it('is 30 s starting 4 s before the press without a transcript', () => {
    expect(defaultClip(100, 3600)).toEqual({ start: 96, end: 126 });
  });
  it('stays inside the episode', () => {
    expect(defaultClip(2, 3600)).toEqual({ start: 0, end: 30 });
    expect(defaultClip(3599, 3600)).toEqual({ start: 3570, end: 3600 });
    expect(defaultClip(3, 4)).toEqual({ start: 0, end: 4 });
  });
  it('snaps to the sentence being spoken and a sentence end near 30 s later', () => {
    const s = sentences([
      { start: 90, end: 99, text: 'One two three four five six seven eight.' },
      { start: 99, end: 124, text: 'A long middle sentence that goes on and on.' },
      { start: 124, end: 131, text: 'The end is here.' },
    ]);
    // press at 100 → 96 is inside the first sentence (starts at 90, 6 s back) → start 90; 90+30 = 120 → nearest end within 6 s: 124
    expect(defaultClip(100, 3600, s)).toEqual({ start: 90, end: 124 });
  });
  it('does not snap a start more than 8 s back', () => {
    const s = sentences([{ start: 50, end: 120, text: 'A very long sentence without an end for a long while.' }]);
    expect(defaultClip(100, 3600, s).start).toBe(96);
  });
});

describe('nudges', () => {
  const c = { start: 100, end: 130 };
  it('move an edge by 5 s', () => {
    expect(nudge(c, 'start', -5, 3600)).toEqual({ start: 95, end: 130 });
    expect(nudge(c, 'end', 5, 3600)).toEqual({ start: 100, end: 135 });
  });
  it('stop at 5 s and 1:30', () => {
    const short = { start: 100, end: 105 };
    expect(canNudge(short, 'start', 5, 3600)).toBe(false);
    expect(canNudge(short, 'end', -5, 3600)).toBe(false);
    expect(nudge(short, 'end', -5, 3600)).toEqual(short);
    const long = { start: 100, end: 190 };
    expect(canNudge(long, 'end', 5, 3600)).toBe(false);
    expect(canNudge(long, 'start', -5, 3600)).toBe(false);
  });
  it('stop at the episode ends', () => {
    expect(nudge({ start: 2, end: 32 }, 'start', -5, 3600)).toEqual({ start: 0, end: 32 });
    expect(canNudge({ start: 0, end: 30 }, 'start', -5, 3600)).toBe(false);
    expect(canNudge({ start: 3570, end: 3600 }, 'end', 5, 3600)).toBe(false);
  });
});

describe('dragging a handle', () => {
  const s = sentences([
    { start: 100, end: 110, text: 'First sentence here.' },
    { start: 110, end: 121, text: 'Second one now.' },
    { start: 121, end: 140, text: 'Third and last.' },
  ]);
  const c = { start: 100, end: 130 };
  it('snaps to a sentence boundary within 1.5 s', () => {
    expect(dragTo(c, 'start', 109, 3600, s)).toEqual({ start: 110, end: 130 });
    expect(dragTo(c, 'end', 122, 3600, s)).toEqual({ start: 100, end: 121 });
  });
  it('moves freely without a transcript or away from boundaries', () => {
    expect(dragTo(c, 'start', 107.3, 3600, s)).toEqual({ start: 107.3, end: 130 });
    expect(dragTo(c, 'start', 109, 3600)).toEqual({ start: 109, end: 130 });
  });
  it('keeps 5 s to 1:30', () => {
    expect(dragTo(c, 'start', 128, 3600)).toEqual({ start: 125, end: 130 });
    expect(dragTo(c, 'end', 400, 3600)).toEqual({ start: 100, end: 190 });
    expect(dragTo(c, 'start', -10, 3600)).toEqual({ start: 40, end: 130 });
  });
});

describe('labels', () => {
  it('names the file with total minutes', () => {
    expect(clipName('Winter Ops at Svalbard', 3458)).toBe('Winter Ops at Svalbard, 57:38');
    expect(mmss(3723)).toBe('62:03');
    expect(lengthLabel(30)).toBe('30s'); // the narrow duration style (fmt.DURATION_STYLE)
    expect(lengthLabel(90)).toBe('1:30');
  });
  it('lists the sentences in the clip', () => {
    const s = sentences([{ start: 0, end: 10, text: 'Before.' }, { start: 98, end: 104, text: 'Starts just before.' }, { start: 104, end: 140, text: 'Inside.' }, { start: 140, end: 150, text: 'After.' }]);
    expect(inClip({ start: 100, end: 130 }, s).map((x) => x.text)).toEqual(['Starts just before.', 'Inside.']);
  });
  it('zooms around the clip, inside the episode', () => {
    expect(zoom({ start: 100, end: 130 }, 3600)).toEqual({ from: 40, to: 190 });
    expect(zoom({ start: 0, end: 30 }, 3600)).toEqual({ from: 0, to: 150 });
  });
  it('estimates progress up to 95%', () => {
    expect(estimate(0, 30, false)).toBe(0);
    expect(estimate(1000, 30, false)).toBe(95);
    expect(estimate(5, 30, false)).toBeLessThan(estimate(5, 30, true));
  });
});
