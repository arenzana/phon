// SPDX-License-Identifier: AGPL-3.0-or-later
import { soundDefault, type SoundKey } from './player/sound';
import { recheckDownloads } from '../downloads';
import { funding, trailers } from './episode/details';
import { LinkCard, TrailerCard } from './episode/extras';
import { Swearing } from '../ui/Swearing';
import { For, Show, createEffect, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import { del, get, patch, type DirectoryShow, type Episode, type Show as ShowT } from '../api';
import { library, online, queue, setLibrary, setState, showToast } from '../state';
import { back, link, match, navigate, route } from '../router';
import { current, load, playNow, refreshAudio } from '../player';
import { metaLine, timeLeft } from '../format';
import { Stroke, PLUS } from '../ui/icons';
import { Switch } from '../ui/Switch';
import { art, frequency, showArt, statusLine } from '../ui/shows';
import { ShowTiles } from '../ui/ShowTiles';
import { DownloadGlyph } from '../ui/DownloadGlyph';
import { CardBar, withNote } from '../ui/CardBar';
import { longPress } from '../ui/EpisodeMenu';
import { platform } from '../platform';
import { t, type PlainKey } from '../i18n';

const PAGE = 30;
const CHECK = 'M5 12.5l4.5 4.5L19 7.5';

type Toggle = 'sends_to_queue' | 'notify' | 'remember_skips';
const TOGGLES: { key: Toggle; label: PlainKey }[] = [
  { key: 'sends_to_queue', label: 'show.setting.sendsToQueue' },
  { key: 'notify', label: 'show.setting.notify' },
  { key: 'remember_skips', label: 'show.setting.rememberSkips' },
];

type Prepare = 'auto' | 'always' | 'never';
const PREPARE: { value: Prepare; label: PlainKey }[] = [
  { value: 'auto', label: 'show.prepare.auto' },
  { value: 'always', label: 'show.prepare.always' },
  { value: 'never', label: 'show.prepare.never' },
];

// Sound processing and Skip silences for this show: Default (null) follows Settings › Sound.
const SOUND_ROWS: { key: SoundKey; label: PlainKey }[] = [
  { key: 'sound_processing', label: 'show.sound.processing' },
  { key: 'skip_silences', label: 'show.sound.skipSilences' },
];
const onOff = (v: boolean) => (v ? t('show.sound.on') : t('show.sound.off'));
const soundChoice = (v: boolean | null | undefined) => (v === true ? 'on' : v === false ? 'off' : '');

const BLEEP: { value: string; label: PlainKey }[] = [
  { value: '', label: 'show.bleep.default' }, { value: 'off', label: 'show.bleep.off' }, { value: 'mute', label: 'show.bleep.mute' }, { value: 'bleep', label: 'show.bleep.bleep' },
];

/** What "Prepare new episodes" does for this show, in a few words. */
function prepareNote(s: ShowT): string {
  if (s.prepare === 'always') return t('show.prepare.note.always');
  if (s.prepare === 'never') return t('show.prepare.note.never');
  const p = s.play_share;
  if (p == null) return t('show.prepare.note.learning');
  if (p >= 0.8) return t('show.prepare.note.almostAll');
  if (p >= 0.5) return t('show.prepare.note.most');
  return t('show.prepare.note.some');
}

/** Feed descriptions are often HTML; show them as plain text. */
const plain = (html?: string) => (html ? new DOMParser().parseFromString(html, 'text/html').body.textContent?.trim() ?? '' : '');

// A show in the Library (/library/:id): artwork, per-show settings and its episodes.
// No artboard of its own; built from Library, Queue, EpisodeInfo and Settings.
export function ShowPage() {
  const id = createMemo(() => Number(match('/library/:id', route())?.id ?? 0));
  const [fetched, setFetched] = createSignal<ShowT | null>(null);
  const show = createMemo(() => (fetched()?.id === id() ? fetched() : null) ?? library().find((s) => s.id === id()) ?? null);
  const [episodes, setEpisodes] = createSignal<Episode[]>([]);
  const [done, setDone] = createSignal(false);
  const [missing, setMissing] = createSignal(false);
  const [more, setMore] = createSignal(false);
  const [confirm, setConfirm] = createSignal(false);
  const [podroll, setPodroll] = createSignal<DirectoryShow[]>([]);
  let busy = false;
  let sentinel!: HTMLDivElement;

  /** fresh: the first page of a show just opened (its list was emptied in the same update, not yet landed). */
  const page = async (show: number, fresh = false) => {
    if (busy || (!fresh && done())) return;
    busy = true;
    try {
      const got = await get<Episode[]>(`/api/shows/${show}/episodes?limit=${PAGE}&offset=${fresh ? 0 : episodes().length}`);
      if (show !== id()) return;
      setEpisodes((list) => { const have = new Set(list.map((e) => e.id)); return [...list, ...got.filter((e) => !have.has(e.id))]; });
      if (got.length < PAGE) setDone(true);
      // A short page can leave the end in view, where the observer does not fire again.
      else requestAnimationFrame(() => { if (sentinel && sentinel.getBoundingClientRect().top < innerHeight + 600) page(show); });
    } catch { /* offline: the sentinel tries again when it comes back into view */ } finally { busy = false; }
  };

  createEffect(id, (sid) => {
    setEpisodes([]); setDone(false); setMissing(false); setMore(false); setConfirm(false); setPodroll([]); busy = false;
    if (!sid) return;
    get<{ podroll: DirectoryShow[] }>(`/api/shows/${sid}/podroll`).then((r) => { if (sid === id()) setPodroll(r.podroll ?? []); }, () => {});
    get<ShowT>('/api/shows/' + sid).then((s) => { if (s.id === id()) setFetched(s); }, (e) => { if (e?.status === 404) setMissing(true); });
    void page(sid, true);
  });

  // Next page when the end of the list comes near.
  const io = new IntersectionObserver((es) => { if (es.some((e) => e.isIntersecting)) page(id()); }, { rootMargin: 600 + 'px 0px' }); // split so the px-to-rem step leaves it alone
  onSettled(() => { if (sentinel) io.observe(sentinel); });
  onCleanup(() => io.disconnect());

  // Swearing, per show: the show's audio override (design notes "Wake words and
  // bleeping"); "" follows the user's setting.
  const bleepOf = (sh: ShowT) => ((sh.audio as Record<string, any> | null | undefined)?.bleep ?? '') as string;
  const setBleep = async (value: string) => {
    const s = show();
    if (!s) return;
    const put = (v: ShowT) => { setFetched(v); setLibrary((list) => list.map((x) => (x.id === v.id ? { ...x, ...v } : x))); };
    const audio = { ...((s.audio as Record<string, any>) ?? {}) };
    if (value) audio.bleep = value; else delete audio.bleep;
    put({ ...s, audio });
    try {
      put(await patch<ShowT>('/api/shows/' + s.id, { audio: Object.keys(audio).length ? audio : null }));
    } catch {
      put(s);
    }
  };

  const setSound = async (key: SoundKey, choice: string) => {
    const s = show();
    if (!s) return;
    const v = choice === 'on' ? true : choice === 'off' ? false : null;
    const put = (x: ShowT) => { setFetched(x); setLibrary((list) => list.map((y) => (y.id === x.id ? { ...y, ...x } : y))); };
    put({ ...s, [key]: v, [`effective_${key}`]: v ?? soundDefault(key) });
    try {
      put(await patch<ShowT>('/api/shows/' + s.id, { [key]: v }));
      if (key === 'sound_processing') { if (current()?.show_id === s.id) void refreshAudio(); recheckDownloads(); }
    } catch {
      put(s);
      showToast({ text: online() ? t('common.error.failed') : t('common.error.offline') });
    }
  };

  const setPrepare = async (value: Prepare) => {
    const s = show();
    if (!s) return;
    const put = (v: ShowT) => { setFetched(v); setLibrary((list) => list.map((x) => (x.id === v.id ? { ...x, ...v } : x))); };
    put({ ...s, prepare: value });
    try {
      put(await patch<ShowT>('/api/shows/' + s.id, { prepare: value }));
    } catch {
      put(s);
      showToast({ text: online() ? t('common.error.failed') : t('common.error.offline') });
    }
  };

  const flip = async (key: Toggle, value: boolean) => {
    const s = show();
    if (!s) return;
    const put = (v: ShowT) => { setFetched(v); setLibrary((list) => list.map((x) => (x.id === v.id ? { ...x, ...v } : x))); };
    put({ ...s, [key]: value });
    try {
      put(await patch<ShowT>('/api/shows/' + s.id, { [key]: value }));
    } catch {
      put(s);
      showToast({ text: online() ? t('common.error.failed') : t('common.error.offline') });
    }
  };

  const unsubscribe = async () => {
    const s = show();
    if (!s) return;
    if (!confirm()) { setConfirm(true); return; }
    try {
      await del('/api/shows/' + s.id);
      setLibrary((list) => list.filter((x) => x.id !== s.id));
      navigate('/library', { replace: true });
      showToast({ text: t('show.toast.unsubscribed') });
    } catch {
      setConfirm(false);
      showToast({ text: online() ? t('common.error.failed') : t('common.error.offline') });
    }
  };

  const queued = (e: Episode) => queue().some((q) => q.id === e.id);
  const toggleQueue = (e: Episode) => {
    if (queued(e)) setState(e, 'none').then(() => showToast({ text: t('show.toast.removedFromQueue'), undo: () => setState(e, 'queued') }), () => {});
    else setState(e, 'queued').then(() => showToast({ text: t('show.toast.addedToQueue'), undo: () => setState(e, e.state === 'queued' ? 'none' : e.state) }), () => {});
  };
  const meta = (e: Episode) => {
    if (e.state === 'played') return [metaLine(e.published_at, 0), t('show.episode.played')].filter(Boolean).join(' · ');
    if (e.position > 0 && e.duration > e.position) return [metaLine(e.published_at, 0), timeLeft(e.duration - e.position)].filter(Boolean).join(' · ');
    return metaLine(e.published_at, e.duration);
  };
  const about = createMemo(() => plain(show()?.description));
  const count = () => show()?.episodes ?? 0;

  return (
    <div class="screen">
      <div style="display: flex; justify-content: space-between">
        <a {...link('/library')} onClick={(ev) => { if (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.button !== 0) return; ev.preventDefault(); back('/library'); }} aria-label={t('common.back')}
          style="width: 44px; height: 44px; border-radius: 22px; border: 0; background: var(--card); box-shadow: 0 1px 4px rgba(23,21,26,0.08); color: var(--ink); display: flex; align-items: center; justify-content: center; cursor: pointer; padding: 0; text-decoration: none">
          <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M15 5l-7 7 7 7" /></svg>
        </a>
      </div>

      <Show when={show()} fallback={<Show when={missing()}><div style="text-align: center; color: var(--sub); font-size: 15px; padding: 24px">{t('show.notFound')}</div></Show>}>
        {(s) => (
          <>
            <div style="display: flex; gap: 16px; margin-top: 18px; align-items: flex-end">
              <div style="position: relative; flex-shrink: 0">
  <img src={showArt(s().id, 256)} alt="" style="width: 128px; height: 128px; border-radius: 22px; object-fit: cover; display: block; flex-shrink: 0; background: var(--soft); box-shadow: 0 12px 30px rgba(23,21,26,0.2)" />
              </div>
              <div style="min-width: 0; padding-bottom: 4px">
                <div style="font-size: 14px; color: var(--sub)">{s().author}</div>
                <Show when={count() || frequency(s())}>
                  <div style="font-size: 13px; color: var(--faint); margin-top: 6px">{[count() ? t('show.episodeCount', { n: count() }) : '', frequency(s())].filter(Boolean).join(' · ')}</div>
                </Show>
                <Show when={statusLine(s())}>
                  <div style="font-size: 13px; color: var(--faint); margin-top: 4px">{statusLine(s())}</div>
                </Show>
              </div>
            </div>
            <h1 class="serif" style="margin: 18px 4px 0; font-size: 24px; line-height: 1.2; letter-spacing: -0.2px">{s().title}</h1>

            <Show when={about()}>
              <button onClick={() => setMore(!more())} aria-expanded={more() ? 'true' : 'false'}
                style={{ display: '-webkit-box', '-webkit-box-orient': 'vertical', '-webkit-line-clamp': more() ? 'unset' : 3, overflow: 'hidden', 'text-align': 'left', background: 'none', border: 0, padding: 0, cursor: 'pointer',
                  'font-size': '15px', 'line-height': 1.5, color: 'var(--ink)', margin: '16px 4px 0', 'user-select': 'text', '-webkit-user-select': 'text', 'white-space': 'pre-line' }}>{about()}</button>
            </Show>

            <Show when={funding(undefined, s()).length}>
              <LinkCard label={t('episode.support')} links={funding(undefined, s())} />
            </Show>
            <Show when={trailers(s()).length}>
              <TrailerCard showId={s().id} list={trailers(s())} />
            </Show>

            <div style="background: var(--card); border-radius: 22px; overflow: hidden; margin-top: 20px">
              <For each={TOGGLES}>
                {(o, i) => (
                  <div style={{ 'min-height': '52px', display: 'flex', 'align-items': 'center', gap: '12px', padding: '0 16px', 'border-top': i() ? '1px solid var(--line)' : '0', 'font-size': '16px' }}>
                    {t(o.label)}
                    <Switch label={t(o.label)} on={!!s()[o.key]} onChange={(v) => flip(o.key, v)} />
                  </div>
                )}
              </For>
              <div style="position: relative; min-height: 60px; display: flex; align-items: center; gap: 12px; padding: 9px 16px; border-top: 1px solid var(--line)">
                <div style="flex: 1; min-width: 0">
                  <div style="font-size: 16px">{t('show.prepare')}</div>
                  <div style="font-size: 13px; color: var(--faint); margin-top: 2px">{prepareNote(s())}</div>
                </div>
                <span style="font-size: 16px; color: var(--sub)">{t(PREPARE.find((o) => o.value === (s().prepare ?? 'auto'))?.label ?? 'show.prepare.auto')}</span>
                <select aria-label={t('show.prepare')} value={s().prepare ?? 'auto'} onChange={(e) => setPrepare(e.currentTarget.value as Prepare)}
                  style="position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; cursor: pointer; font-size: 16px">
                  <For each={PREPARE}>{(o) => <option value={o.value}>{t(o.label)}</option>}</For>
                </select>
              </div>
              <For each={SOUND_ROWS}>
                {(r) => {
                  const own = () => soundChoice(s()[r.key]);
                  const shown = () => (own() ? onOff(own() === 'on') : t('show.sound.default', { value: onOff(soundDefault(r.key)) }));
                  return (
                    <div style="position: relative; min-height: 52px; display: flex; align-items: center; gap: 12px; padding: 0 16px; border-top: 1px solid var(--line)">
                      <div style="flex: 1; font-size: 16px">{t(r.label)}</div>
                      <span style="font-size: 16px; color: var(--sub)">{shown()}</span>
                      <select aria-label={t(r.label)} value={own()} onChange={(e) => setSound(r.key, e.currentTarget.value)}
                        style="position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; cursor: pointer; font-size: 16px">
                        <option value="">{t('show.sound.default', { value: onOff(soundDefault(r.key)) })}</option>
                        <option value="on">{t('show.sound.on')}</option>
                        <option value="off">{t('show.sound.off')}</option>
                      </select>
                    </div>
                  );
                }}
              </For>
              <div style="position: relative; min-height: 52px; display: flex; align-items: center; gap: 12px; padding: 0 16px; border-top: 1px solid var(--line)">
                <div style="flex: 1; font-size: 16px">{t('show.bleep')}</div>
                <span style="font-size: 16px; color: var(--sub)">{(() => { const o = BLEEP.find((x) => x.value === bleepOf(s())); return o ? t(o.label) : ''; })()}</span>
                <select aria-label={t('show.bleep')} value={bleepOf(s())} onChange={(e) => setBleep(e.currentTarget.value)}
                  style="position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; cursor: pointer; font-size: 16px">
                  <For each={BLEEP}>{(o) => <option value={o.value}>{t(o.label)}</option>}</For>
                </select>
              </div>
            </div>
            <div style="background: var(--card); border-radius: 22px; overflow: hidden; margin-top: 10px">
              <button onClick={unsubscribe} onBlur={() => setConfirm(false)}
                style="width: 100%; min-height: 52px; display: flex; align-items: center; padding: 0 16px; border: 0; background: none; font: inherit; font-size: 16px; font-weight: 600; color: var(--accent-text); cursor: pointer; text-align: left">
                {confirm() ? t('show.unsubscribe.confirm', { title: s().title }) : t('show.unsubscribe')}
              </button>
            </div>
          </>
        )}
      </Show>

      <Show when={episodes().length}>
        <div style="font-size: 12px; font-weight: 700; letter-spacing: 1px; text-transform: uppercase; color: var(--sub); margin: 26px 12px 10px">{t('show.episodes')}</div>
      </Show>
      <div style="display: flex; flex-direction: column; gap: 8px">
        <For each={episodes()}>
          {(e) => {
            const played = () => e.state === 'played';
            return (
              <div ref={(el) => longPress(el, () => e)} style={{ position: 'relative', background: 'var(--card)', 'border-radius': '22px', padding: '10px', display: 'flex', gap: '14px', 'align-items': 'center',
                opacity: !online() && !platform.downloads.isDownloaded(e.id) ? 0.5 : 1 }}>
                <CardBar id={e.id} />
                <button aria-label={t('show.a11y.playEpisode', { title: e.title })} onClick={() => playNow(e)} style="display: flex; flex-shrink: 0; border-radius: 14px; border: 0; padding: 0; background: var(--soft); cursor: pointer">
                  <img src={art(e.id, 120)} alt="" loading="lazy" style={{ width: '60px', height: '60px', 'border-radius': '14px', 'object-fit': 'cover', 'flex-shrink': 0, opacity: played() ? 0.6 : 1 }} />
                </button>
                <a {...link('/episode/' + e.id)} style="flex: 1; min-width: 0; display: block; text-decoration: none; color: inherit">
                  <div class="clamp2" style={{ 'font-size': '16px', 'font-weight': 600, 'line-height': 1.25, color: played() ? 'var(--sub)' : 'inherit' }}>{e.title}<Swearing e={e} /></div>
                  <div style="font-size: 13px; color: var(--sub); margin-top: 2px; display: flex; align-items: center; gap: 6px"><DownloadGlyph id={e.id} size={14} /><span class="ellipsis">{withNote(e.id, meta(e))}</span></div>
                </a>
                <Show when={e.has_audio}>
                  <button class={["rb", { acc: !queued(e) }]} aria-label={queued(e) ? t('show.a11y.removeFromQueue') : t('show.a11y.addToQueue')} aria-pressed={queued(e) ? 'true' : 'false'} onClick={() => toggleQueue(e)}
                    style={queued(e) ? 'background: var(--sel); color: var(--on-sel)' : 'background: var(--accent); color: var(--on-accent)'}>
                    <Show when={queued(e)} fallback={<Stroke d={PLUS} size={17} width={2.4} join={false} />}><Stroke d={CHECK} size={17} width={2.4} /></Show>
                  </button>
                </Show>
              </div>
            );
          }}
        </For>
      </div>
      <div ref={sentinel} style="height: 1px" />

      {/* The show's podroll, under the last episode. Built like "Recommended by" on Episode info. */}
      <Show when={done() && podroll().length && show()}>
        <div style="font-size: 12px; font-weight: 700; letter-spacing: 1px; text-transform: uppercase; color: var(--sub); margin: 26px 12px 10px">{t('episode.recommendedBy', { show: show()!.title })}</div>
        <ShowTiles list={podroll()} />
      </Show>
    </div>
  );
}
