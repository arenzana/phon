// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest';

// Every <audio> the player makes records what play() saw, synchronously.
const plays: { src: string; muted: boolean }[] = [];
class FakeAudio {
  src = ''; muted = false; volume = 1; playbackRate = 1; currentTime = 0; readyState = 0; paused = true; preload = '';
  private ls: Record<string, ((e?: unknown) => void)[]> = {};
  addEventListener(t: string, f: () => void) { (this.ls[t] ??= []).push(f); }
  removeEventListener() {}
  load() {}
  removeAttribute(a: string) { if (a === 'src') this.src = ''; }
  pause() { this.paused = true; }
  play() { plays.push({ src: this.src, muted: this.muted }); this.paused = false; return Promise.resolve(); }
}
vi.stubGlobal('Audio', FakeAudio);
const mem = new Map<string, string>();
vi.stubGlobal('localStorage', { getItem: (k: string) => mem.get(k) ?? null, setItem: (k: string, v: string) => void mem.set(k, String(v)), removeItem: (k: string) => void mem.delete(k), key: (i: number) => [...mem.keys()][i] ?? null, get length() { return mem.size; }, clear: () => mem.clear() });
// The network never answers: whatever plays must have started before any await.
vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})));
vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }));

const ep = (id: number, position = 0) => ({ id, show_id: 1, title: 't', show_title: 's', duration: 3600, position, state: 'queued', has_audio: true } as any);

describe('tap to play', () => {
  beforeEach(() => { plays.length = 0; });

  it('calls audio.play() with the episode audio inside the tap, before any await', async () => {
    const { load } = await import('./player');
    void load(ep(42));
    const real = plays.filter((p) => !p.src.startsWith('data:'));
    expect(real.map((p) => p.src)).toEqual(['/api/episodes/42/audio']);
    expect(real[0].muted).toBe(false);
  });

  it('a resumed episode starts muted until the status gives its timeline and position', async () => {
    const { load } = await import('./player');
    void load(ep(43, 600));
    const real = plays.filter((p) => !p.src.startsWith('data:'));
    expect(real.map((p) => p.src)).toEqual(['/api/episodes/43/audio']);
    expect(real[0].muted).toBe(true);
  });

  it('playNow plays and opens the player on a phone', async () => {
    const { playNow, current } = await import('./player');
    const { route } = await import('./router');
    playNow(ep(44));
    expect(plays.some((p) => p.src === '/api/episodes/44/audio')).toBe(true);
    expect(current()?.id).toBe(44);
    expect(route()).toBe('/player');
  });
});

describe('rendition switch points', () => {
  it('are the middles of the silences and the chapter boundaries, in source time', async () => {
    const { switchPoints } = await import('./player');
    expect(switchPoints([[12.4, 13.1], [40, 41]], [{ start: 0, end: 30 }, { start: 30, end: 0 }])).toEqual([12.75, 30, 30, 40.5]);
    expect(switchPoints(undefined, [])).toEqual([]);
  });
});

describe('source choice (std1 or the original, one timeline)', () => {
  const st = (o: any) => ({ state: 'ready', rendition: { key: 'std1-k', bytes: 1, content_type: 'audio/mp4', duration: 3600, timeline: [{ start: 0, end: 10 }] }, ...o });

  it('plays the rendition when Sound processing is on and it is ready, else the original', async () => {
    const { choose } = await import('./player');
    expect(choose(7, st({}) as any, { processing: true })).toMatchObject({ kind: 'ready', key: 'std1-k', url: '/api/episodes/7/audio?v=std1-k' });
    expect(choose(7, st({}) as any, { processing: false })).toMatchObject({ kind: 'original', key: 'original', url: '/api/episodes/7/audio?v=original' });
    expect(choose(7, { state: 'original', processing: 'off' } as any, { processing: false })).toMatchObject({ kind: 'original' });
    expect(choose(7, { state: 'original' } as any, { processing: true })).toMatchObject({ kind: 'original' });
    expect(choose(7, { state: 'preparing' } as any, { processing: true })).toMatchObject({ kind: 'stream' });
  });

  it('a server source has no timeline, so a switch keeps currentTime; only a stored legacy download keeps its map', async () => {
    const { choose } = await import('./player');
    expect(choose(7, st({}) as any, { processing: true })!.timeline).toEqual([]);
    expect(choose(7, st({}) as any, { processing: false })!.timeline).toEqual([]);
    // A download plays the file it stored, whatever the switch says now (the download sync replaces it).
    expect(choose(7, st({}) as any, { stored: true, processing: false })).toMatchObject({ kind: 'ready', timeline: [{ start: 0, end: 10 }] });
  });
});

describe('Skip silences in the player', () => {
  const setup = async (skip: boolean | null, deflt = false) => {
    const player = await import('./player');
    const state = await import('./state');
    const { flush } = await import('solid-js');
    player.closePlayer();
    state.setMe({ settings: { skip_silences: deflt } } as any);
    state.setLibrary([{ id: 1, skip_silences: skip } as any]);
    player.setCurrent(ep(70)); player.setLength(100); player.setPosition(0);
    player.setChapters([{ id: 1, start: 50, end: 60, skip: true } as any]);
    player.setSilences([[10, 11], [20, 20.5], [60.1, 61]]);
    flush();
    return { player, state, flush };
  };

  it('a seek into a silence lands at its end when on, and stays when off', async () => {
    let { player, flush } = await setup(true);
    player.seekTo(10.4); flush();
    expect(player.position()).toBe(11);
    player.seekTo(55); flush(); // the skipped chapter and the silence after it are one span
    expect(player.position()).toBe(61);
    ({ player, flush } = await setup(false, true)); // the show's own Off beats the default On
    player.seekTo(10.4); flush();
    expect(player.position()).toBe(10.4);
    player.seekTo(55); flush(); // chapter skips apply either way
    expect(player.position()).toBe(60);
  });

  it('time left leaves out the silences ahead only when on, at the current speed', async () => {
    let { player, state, flush } = await setup(null, true); // follows the default: on
    expect(player.remaining()).toBeCloseTo(100 - 1 - 0.5 - 11, 6); // the chapter and the silence 0.1 s after it merge into 50–61
    player.setRate(2); flush();
    expect(player.remaining()).toBeCloseTo((100 - 12.5) / 2, 6);
    player.setRate(1);
    ({ player, state, flush } = await setup(null, false));
    expect(player.remaining()).toBeCloseTo(90, 6);
    state.setMe(null); state.setLibrary([]); player.closePlayer();
  });
});

describe('position reports', () => {
  const positionPuts = () => (fetch as any).mock.calls.filter((c: any[]) => String(c[0]).endsWith('/position'));

  it('an idle tab does not report a position nothing played to (pause, hide, leave)', async () => {
    const { load, setCurrent, setAudioState, closePlayer } = await import('./player');
    closePlayer();
    // A restored episode in the mini player, no audio attached.
    setCurrent(ep(50, 300)); setAudioState('idle');
    (fetch as any).mockClear();
    window.dispatchEvent(new Event('pagehide'));
    expect(positionPuts()).toHaveLength(0);
    // Loaded but nothing played yet.
    void load(ep(51, 300), { autoplay: false });
    setAudioState('original');
    (fetch as any).mockClear();
    window.dispatchEvent(new Event('pagehide'));
    expect(positionPuts()).toHaveLength(0);
  });
});

describe('skip settings', () => {
  it('skip back and forward follow Settings, 15 s and 30 s by default', async () => {
    const { skipBackSeconds, skipForwardSeconds } = await import('./player');
    const { setMe } = await import('./state');
    const { flush } = await import('solid-js');
    setMe(null); flush(); // signal writes land at the next update
    expect([skipBackSeconds(), skipForwardSeconds()]).toEqual([15, 30]);
    setMe({ settings: { skip_back: 10, skip_forward: 45 } } as any); flush();
    expect([skipBackSeconds(), skipForwardSeconds()]).toEqual([10, 45]);
    setMe(null);
  });
});

describe('Stream on cellular off (cellular.ts)', () => {
  beforeEach(() => { plays.length = 0; });

  it('on cellular, an episode not downloaded does not play until Play anyway', async () => {
    Object.defineProperty(navigator, 'connection', { value: { type: 'cellular' }, configurable: true });
    const cellular = await import('./cellular');
    cellular.setStreamOnCellular(false);
    try {
      const { load, audioState, playAnyway } = await import('./player');
      void load(ep(61));
      expect(plays.filter((p) => !p.src.startsWith('data:'))).toEqual([]);
      (await import('solid-js')).flush();
      expect(audioState()).toBe('cellular');
      playAnyway();
      expect(plays.filter((p) => !p.src.startsWith('data:')).map((p) => p.src)).toEqual(['/api/episodes/61/audio']);
      // allowed for that episode only
      plays.length = 0;
      void load(ep(62));
      expect(plays.filter((p) => !p.src.startsWith('data:'))).toEqual([]);
    } finally {
      cellular.setStreamOnCellular(true);
      delete (navigator as any).connection;
    }
  });

  it('on Wi-Fi it plays as before', async () => {
    Object.defineProperty(navigator, 'connection', { value: { type: 'wifi' }, configurable: true });
    const cellular = await import('./cellular');
    cellular.setStreamOnCellular(false);
    try {
      const { load } = await import('./player');
      void load(ep(63));
      expect(plays.filter((p) => !p.src.startsWith('data:')).map((p) => p.src)).toEqual(['/api/episodes/63/audio']);
    } finally {
      cellular.setStreamOnCellular(true);
      delete (navigator as any).connection;
    }
  });
});

describe('Wi-Fi gone mid-stream with Stream on cellular off', () => {
  it('stops and shows the cellular message; a downloaded episode keeps playing', async () => {
    Object.defineProperty(navigator, 'connection', { value: { type: 'wifi' }, configurable: true });
    const cellular = await import('./cellular');
    cellular.setStreamOnCellular(false);
    const solid = await import('solid-js');
    try {
      const { load, audioState, playing } = await import('./player');
      void load(ep(71));
      expect(plays.some((p) => p.src === '/api/episodes/71/audio')).toBe(true);
      (navigator as any).connection.type = 'cellular';
      cellular.resetForTests(); // fires the change listeners
      solid.flush();
      expect(audioState()).toBe('cellular');
      expect(playing()).toBe(false);
    } finally {
      cellular.setStreamOnCellular(true);
      delete (navigator as any).connection;
    }
  });
});

describe('bleep swearing at playback', () => {
  it('mutes inside a profanity span and only there; off follows the show; pause unmutes', async () => {
    const player = await import('./player');
    const state = await import('./state');
    const { flush } = await import('solid-js');
    void player.load(ep(80)); // plays (FakeAudio: not paused)
    state.setMe({ settings: { audio: { bleep: 'mute' } } } as any);
    state.setLibrary([{ id: 1 } as any]);
    flush();
    const el = player.bleepTest.el() as unknown as FakeAudio;
    el.paused = false; el.muted = false;
    player.bleepTest.spans([[10, 10.6], [30, 30.4]]);
    player.bleepTest.check(9.9);
    expect(el.muted).toBe(false);
    player.bleepTest.check(10.2); // a seek into the span mutes at once
    expect(el.muted).toBe(true);
    player.bleepTest.check(10.6); // its end: unmuted
    expect(el.muted).toBe(false);
    player.bleepTest.check(30.1);
    expect(el.muted).toBe(true);
    el.paused = true; player.bleepTest.check(30.1); // paused: never left muted
    expect(el.muted).toBe(false);
    el.paused = false;
    state.setLibrary([{ id: 1, audio: { bleep: 'off' } } as any]); flush(); // the show's Off beats the default
    player.bleepTest.check(10.2);
    expect(el.muted).toBe(false);
    state.setLibrary([{ id: 1, audio: { bleep: 'bleep' } } as any]); flush(); // bleep without Web Audio (this test env, like iOS): mute only
    player.bleepTest.check(10.2);
    expect(el.muted).toBe(true);
    player.closePlayer();
    expect(el.muted).toBe(false);
    state.setMe(null); state.setLibrary([]);
  });

  it('never unmutes audio it did not mute (a resumed episode waiting for its position)', async () => {
    const player = await import('./player');
    const state = await import('./state');
    const { flush } = await import('solid-js');
    void player.load(ep(81));
    state.setMe({ settings: { audio: { bleep: 'mute' } } } as any); flush();
    const el = player.bleepTest.el() as unknown as FakeAudio;
    el.paused = false; el.muted = true; // muted by someone else
    player.bleepTest.spans([[10, 10.6]]);
    player.bleepTest.check(10.2);
    player.bleepTest.check(11);
    expect(el.muted).toBe(true);
    el.muted = false; player.closePlayer(); state.setMe(null);
  });
});
