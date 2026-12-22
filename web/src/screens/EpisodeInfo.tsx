// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import { createRequest } from '../request';
import { get, type Chapter, type DirectoryShow, type Episode, type Show as ShowT } from '../api';
import { bookmarksFor, removeBookmark } from '../bookmarks';
import { ShowTiles } from '../ui/ShowTiles';
import { inbox, queue, ready, setState, showToast, triage } from '../state';
import { current, load, play, playing, position } from '../player';
import { back, match, navigate } from '../router';
import { duration } from '../format';
import { t } from '../i18n';
import { languageName, pct } from '../i18n/fmt';
import { notes } from './episode/notes';
import { clip, playAt, playClip, stopClip } from './episode/clip';
import { PersonSheet, pastel, roleName, Avatar } from './episode/people';
import { Bookmarks, Comments, Details, Label, MoreSheet, Places, type Comment, type Row } from './episode/sections';
import { art, contentLinks, dayLabel, frequency, funding, lengthText, license, persons, places, published, safeUrl, seasonRow, shortNumber, soundbite, trailers } from './episode/details';
import { LinkCard } from './episode/extras';
import { playingTrailer, toggleTrailer } from '../trailer';
import './episode/episode.css';
import { platform } from '../platform';
import { T as CELL } from '../cellular';
import { DownloadGlyph, Ring as DownloadRingBase, downloadInfo, progressOf } from '../ui/DownloadGlyph';
import type { DownloadInfo } from '../platform';
const DownloadRing = (p: { info: DownloadInfo }) => <DownloadRingBase d={p.info} size={16} />;

// Episode info: the notes, comments, people, places and details of one episode.
// design canvas EpisodeInfo

export function EpisodeInfo() {
  const id = createMemo(() => Number(match('/episode/:id')?.id) || 0);
  const [fetched] = createRequest(id, (i) => get<Episode>(`/api/episodes/${i}`));
  // Until the server answers, what the Inbox or Queue already knows.
  const ep = createMemo<Episode | undefined>(() => {
    const f = fetched.state === 'ready' || fetched.state === 'refreshing' ? fetched() : undefined;
    if (f && f.id === id()) return f;
    return inbox().find((e) => e.id === id()) ?? queue().find((e) => e.id === id());
  });
  const showId = createMemo(() => ep()?.show_id || undefined);
  const [show] = createRequest(showId, (i) => get<ShowT>(`/api/shows/${i}`).catch(() => undefined));
  const [recent] = createRequest(showId, (i) => get<Episode[]>(`/api/shows/${i}/episodes?limit=200`).catch(() => [] as Episode[]));
  const [chapters] = createRequest(id, (i) => get<Chapter[]>(`/api/episodes/${i}/chapters`).catch(() => [] as Chapter[]));
  const [comments] = createRequest(id, (i) => get<Comment[]>(`/api/episodes/${i}/comments`).catch(() => [] as Comment[]));
  const [podroll] = createRequest(showId, (i) => get<{ podroll: DirectoryShow[] }>(`/api/shows/${i}/podroll`).then((r) => r.podroll ?? [], () => [] as DirectoryShow[]));
  const sh = () => (show.state === 'ready' ? show() : undefined);

  // Where the episode is now: the lists are the truth once loaded, so a change made elsewhere shows here.
  const [moved, setMoved] = createSignal<{ id: number; state: Episode['state'] } | null>(null);
  const state = createMemo<Episode['state']>(() => {
    const i = id();
    if (ready() && queue().some((e) => e.id === i)) return 'queued';
    if (ready() && inbox().some((e) => e.id === i)) return 'inbox';
    const m = moved();
    if (m && m.id === i) return m.state;
    const s = ep()?.state ?? 'none';
    return ready() && (s === 'queued' || s === 'inbox') ? 'none' : s;
  });
  const change = (e: Episode, to: Episode['state'], text: string) => {
    const before = state();
    setMoved({ id: e.id, state: to });
    setState(e, to).then(() => showToast({ text, undo: () => { setMoved({ id: e.id, state: before }); setState(e, before).catch(() => {}); } }), () => setMoved(null));
  };
  const toggleQueue = () => {
    const e = ep();
    if (!e) return;
    if (state() === 'queued') change(e, 'none', t('episode.toast.removedFromQueue'));
    else if (state() === 'inbox') triage.queue(e);
    else change(e, 'queued', t('episode.toast.addedToQueue'));
  };

  const playEpisode = () => {
    const e = ep();
    if (!e) return;
    if (current()?.id !== e.id) load(e);
    else if (!playing()) play();
    navigate('/player');
  };

  // Show notes
  const [open, setOpen] = createSignal(false);
  const [overflows, setOverflows] = createSignal(false);
  createEffect(id, () => { setOpen(false); setOverflows(false); });
  const body = createMemo(() => { const n = notes(ep()?.description ?? '', ep()?.duration ?? 0); return { ...n, nodes: Array.from(n.nodes.childNodes) }; });
  let notesEl: HTMLDivElement | undefined;
  createEffect(() => { body(); return open(); }, (isOpen) => {
    if (isOpen) { if (notesEl) notesEl.style.maxHeight = ''; return; }
    requestAnimationFrame(() => {
      const el = notesEl;
      if (!el) return;
      // Three lines, cut at the end of a line box (a heading or list below must not show half).
      el.style.maxHeight = 'none';
      const limit = parseFloat(getComputedStyle(el).lineHeight) * 3 + 1, top = el.getBoundingClientRect().top;
      const r = document.createRange();
      r.selectNodeContents(el);
      let cut = 0;
      for (const b of Array.from(r.getClientRects())) { const y = b.bottom - top; if (y <= limit && y > cut) cut = y; }
      const over = el.scrollHeight > limit + 1;
      el.style.maxHeight = over ? Math.ceil(cut || limit) + 'px' : '';
      setOverflows(over);
    });
  });
  const tapNotes = (ev: MouseEvent) => {
    const t = (ev.target as Element).closest?.('button.ts') as HTMLElement | null;
    const e = ep();
    if (t && e) { ev.stopPropagation(); playAt(e, Number(t.dataset.t)); return; }
    if (!open() && overflows() && !(ev.target as Element).closest?.('a')) setOpen(true);
  };

  // Clip
  const bite = createMemo(() => (ep() ? soundbite(ep()!) : null));
  const clipOn = () => clip()?.id === id();
  const [tick, setTick] = createSignal(0);
  let timer: number | undefined;
  createEffect(clipOn, (on) => {
    clearInterval(timer);
    if (on) timer = window.setInterval(() => setTick((t) => t + 1), 220);
  });
  onCleanup(() => clearInterval(timer));
  const BARS = [['6px', '11px', '8px', '14px', '7px'], ['9px', '15px', '6px', '13px', '10px'], ['12px', '8px', '14px', '7px', '11px'], ['7px', '13px', '10px', '9px', '15px']];
  const bars = () => (clipOn() ? BARS[1 + (tick() % 3)] : BARS[0]);
  const clipLeft = () => { const c = clip(); return c ? Math.max(0, Math.ceil(c.end - Math.max(position(), c.start))) : 0; };
  // The whole sentence is one message: "a 30 second clip" is a compound adjective in English.
  const clipAria = () => { const b = bite(); if (!b) return ''; const s = Math.round(b.duration); return s < 120 ? t('episode.a11y.playClipSeconds', { n: s }) : t('episode.a11y.playClipMinutes', { n: Math.round(s / 60) }); };
  const clock = (s: number) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
  const tapClip = () => { const e = ep(), b = bite(); if (!e || !b) return; if (clipOn()) stopClip(); else playClip(e, b); };

  // People
  const people = createMemo(() => (ep() ? persons(ep()!, sh()) : []));
  const [person, setPerson] = createSignal<number | null>(null);
  createEffect(id, () => { setPerson(null); });

  const placeList = createMemo(() => (ep() ? places(ep()!, sh()) : []));

  const rows = createMemo<Row[]>(() => {
    const e = ep();
    if (!e) return [];
    const out: Row[] = [];
    const s = seasonRow(e);
    if (s) out.push({ k: s[0], v: s[1] });
    if (e.published_at) out.push({ k: t('episode.details.published'), v: published(e.published_at) });
    const len = lengthText(e.duration, chapters() ?? []);
    if (len) out.push({ k: t('episode.details.length'), v: len });
    if (e.spoken_language) out.push({ k: t('episode.details.spokenIn'), v: languageName(e.spoken_language) });
    const f = frequency(sh(), (recent() ?? []).filter((x) => x.kind !== 'trailer').slice(0, 9).map((x) => x.published_at));
    if (f) out.push({ k: t('episode.details.newEpisodes'), v: f });
    const trailer = (recent() ?? []).find((x) => x.kind === 'trailer' && x.has_audio && x.id !== e.id);
    if (trailer) out.push({ k: t('episode.details.trailer'), v: t('episode.details.trailer.play'), accent: true, onClick: () => { load(trailer); navigate('/player'); } });
    else {
      const tr = trailers(sh())[0], s = sh();
      if (tr && s) out.push({ k: t('episode.details.trailer'), v: playingTrailer() === `${s.id}/${tr.n}` ? t('episode.details.trailer.pause') : t('episode.details.trailer.play'), accent: true, onClick: () => toggleTrailer(s.id, tr.n) });
    }
    const l = license(e, sh());
    if (l) out.push({ k: t('episode.details.license'), v: l.text, href: l.url || undefined });
    return out;
  });

  const recs = () => (podroll.state === 'ready' ? podroll() ?? [] : []);
  const marks = createMemo(() => bookmarksFor(id()));
  const chapterAt = (t: number) => (chapters() ?? []).find((c) => c.start <= t && t < c.end)?.title ?? '';
  const unmark = (b: Parameters<typeof removeBookmark>[0]) =>
    removeBookmark(b).then(() => showToast({ text: t('episode.toast.bookmarkRemoved') }), () => showToast({ text: t('common.error.failed') }));
  const queued = () => state() === 'queued';
  const [more, setMore] = createSignal(false);
  createEffect(id, () => { setMore(false); });

  return (
    <div class="screen" style="padding-top: calc(18px + var(--safe-top))">
      <div style="display: flex; justify-content: space-between">
        <a class="ep-ic" href="/" aria-label={t('common.back')} onClick={(e) => { if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return; e.preventDefault(); back('/'); }}>
          <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M15 5l-7 7 7 7" /></svg>
        </a>
        <button class="ep-ic" aria-label={t('episode.a11y.more')} disabled={!ep()} onClick={() => setMore(true)}>
          <svg style="width: 20px; height: 20px" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><circle cx="5" cy="12" r="1.9" /><circle cx="12" cy="12" r="1.9" /><circle cx="19" cy="12" r="1.9" /></svg>
        </button>
      </div>

      <Show when={ep()} fallback={
        <Show when={fetched.state === 'errored'}>
          <div style="text-align: center; padding: 90px 24px 0"><div class="serif" style="font-size: 26px">{t('episode.notFound')}</div></div>
        </Show>
      }>
        {(e) => (
          <>
            <div style="display: flex; gap: 16px; margin-top: 18px; align-items: flex-end">
              <button aria-label={t('episode.a11y.play')} onClick={playEpisode}
                style="position: relative; display: block; flex-shrink: 0; border-radius: 22px; border: 0; padding: 0; background: var(--soft); cursor: pointer">
                <img src={art('episode', e().id, 384)} alt="" style="width: 128px; height: 128px; border-radius: 22px; object-fit: cover; display: block; box-shadow: 0 12px 30px rgba(23,21,26,0.2)" />
                <span style="position: absolute; right: 8px; bottom: 8px; width: 36px; height: 36px; border-radius: 18px; background: rgba(255,255,255,0.92); color: #17151A; display: flex; align-items: center; justify-content: center; box-shadow: 0 2px 8px rgba(0,0,0,0.2)">
                  <svg style="width: 16px; height: 16px" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><path d="M8 4.5v15l12-7.5z" /></svg>
                </span>
              </button>
              <div style="min-width: 0; padding-bottom: 4px">
                <div style="font-size: 14px; color: var(--sub)">{e().show_title}</div>
                <div style="font-size: 13px; color: var(--faint); margin-top: 6px; display: flex; align-items: center; gap: 6px"><DownloadGlyph id={e().id} size={14} /><span>{[dayLabel(e().published_at), duration(e().duration), shortNumber(e())].filter(Boolean).join(' · ')}</span></div>
              </div>
            </div>
            <h1 style="margin: 18px 4px 0; font-family: var(--serif); font-size: 24px; font-weight: 600; line-height: 1.2; letter-spacing: -0.2px; overflow-wrap: anywhere">{e().title}</h1>

            <div style="display: flex; gap: 8px; margin-top: 16px">
              <Show when={bite()}>
                <button onClick={tapClip} aria-label={clipOn() ? t('episode.a11y.stopClip') : clipAria()}
                  style={`height: 40px; padding: 0 14px 0 10px; border-radius: 20px; border: 0; cursor: pointer; font: inherit; font-size: 14px; font-weight: 600; display: flex; align-items: center; gap: 8px; background: ${clipOn() ? 'var(--sel)' : 'var(--card)'}; color: ${clipOn() ? 'var(--on-sel)' : 'var(--ink)'}; font-variant-numeric: tabular-nums`}>
                  <span style="display: flex; align-items: flex-end; gap: 2px; height: 16px" aria-hidden="true">
                    <For each={bars()}>{(b) => <span style={`width: 3px; border-radius: 2px; background: currentColor; height: ${b}`} />}</For>
                  </span>
                  {clipOn() ? clock(clipLeft()) : t('episode.action.clip')}
                </button>
              </Show>
              <button class={{ acc: !queued() }} onClick={toggleQueue} aria-label={queued() ? t('episode.a11y.removeFromQueue') : t('episode.a11y.addToQueue')} aria-pressed={queued() ? 'true' : 'false'}
                style={`height: 40px; padding: 0 14px; border-radius: 20px; border: 0; cursor: pointer; font: inherit; font-size: 14px; font-weight: 600; display: flex; align-items: center; gap: 6px; background: ${queued() ? 'var(--tint)' : 'var(--accent)'}; color: ${queued() ? 'var(--accent-text)' : 'var(--on-accent)'}`}>
                <Show when={queued()} fallback={
                  <svg style="width: 16px; height: 16px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round"><path d="M12 5v14M5 12h14" /></svg>
                }>
                  <svg style="width: 16px; height: 16px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12.5l4.5 4.5L19 7.5" /></svg>
                </Show>
                {queued() ? t('episode.action.queued') : t('episode.action.queue')}
              </button>
              <Show when={e().has_audio}>
                {(() => {
                  const d = () => downloadInfo(e().id);
                  // The button's state as an id; label and spoken text both come from it.
                  type DL = 'none' | 'done' | 'downloading' | 'queued' | 'preparing' | 'paused' | 'failed';
                  const st = (): DL => { const x = d(); return x && ['done', 'downloading', 'queued', 'preparing', 'paused', 'failed'].includes(x.state) ? (x.state as DL) : 'none'; };
                  const percent = () => { const x = d(); return x ? pct(Math.round(progressOf(x) * 100)) : ''; };
                  const label = () => {
                    const x = d();
                    if (!x) return 'Download';
                    if (x.state === 'done') return 'Downloaded';
                    if (x.state === 'downloading') return Math.round(progressOf(x) * 100) + '%';
                    if (x.state === 'queued' && platform.downloads.waitingForWifi(e().id)) return CELL.waiting;
                    return { queued: 'Waiting', preparing: 'Preparing', paused: 'Paused', failed: 'Retry' }[x.state] ?? 'Download';
                  };
                  const tap = () => {
                    const x = d();
                    if (!x) void platform.downloads.start(e());
                    else if (x.state === 'failed' || x.state === 'paused') void platform.downloads.resume(e().id);
                    else if (x.state === 'downloading') void platform.downloads.pause(e().id);
                    else if (x.state === 'done') void platform.downloads.remove(e().id).then(() => showToast({ text: t('episode.toast.downloadRemoved'), undo: () => void platform.downloads.start(e()) }));
                    else void platform.downloads.remove(e().id);
                  };
                  const aria = () => ({ Download: 'Download', Downloaded: 'Downloaded, tap to remove', Waiting: 'Waiting to download, tap to cancel', [CELL.waiting]: `${CELL.waiting}, tap to cancel`, Preparing: 'Being prepared, tap to cancel', Paused: 'Paused, tap to resume', Retry: 'Download failed, tap to retry' } as Record<string, string>)[label()] ?? `Downloading ${label()}, tap to pause`;
                  return (
                    <button onClick={tap} aria-label={aria()}
                      style="height: 40px; padding: 0 14px 0 12px; border-radius: 20px; border: 0; cursor: pointer; font: inherit; font-size: 14px; font-weight: 600; display: flex; align-items: center; gap: 7px; background: var(--card); color: var(--ink); font-variant-numeric: tabular-nums">
                      <Show when={d()?.state === 'done' ? d() : undefined} fallback={<svg style="width: 16px; height: 16px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M12 4.5v11M7 11l5 5 5-5M5 19.5h14" /></svg>}>
                        {(x) => <span style="display: inline-flex"><DownloadRing info={x()} /></span>}
                      </Show>
                      {label()}
                    </button>
                  );
                })()}
              </Show>
            </div>

            <Show when={!body().empty}>
              <div ref={notesEl} class={['ep-notes', { plain: body().plain, clamped: !open() }]} onClick={tapNotes}>
                {body().nodes}
                <Show when={!open() && overflows()}>
                  <button class="ep-more" onClick={(ev) => { ev.stopPropagation(); setOpen(true); }}>{t('episode.notes.more')}</button>
                </Show>
              </div>
            </Show>

            <Show when={(comments() ?? []).length}>
              <Comments list={comments()!} />
            </Show>

            <Show when={people().length}>
              <Label>{t('episode.people')}</Label>
              <div class="hs" style="display: flex; gap: 18px; overflow-x: auto; margin: 0 -16px; padding: 0 20px">
                <For each={people()} keyed={false}>
                  {(p, i) => {
                    const c = () => pastel(i);
                    return (
                      <button onClick={() => setPerson(i)} style="width: 76px; flex-shrink: 0; align-self: flex-start; text-align: center; color: var(--ink); border: 0; background: none; padding: 0; font: inherit; cursor: pointer">
                        <Avatar name={p().name} image={p().image} size={64} font={20} bg={c()[0]} fg={c()[1]} />
                        <div style="font-size: 13px; font-weight: 600; margin-top: 8px; line-height: 1.2">{p().name}</div>
                        <div style="font-size: 12px; color: var(--sub); margin-top: 2px">{roleName(p().role)}</div>
                      </button>
                    );
                  }}
                </For>
              </div>
            </Show>

            <Show when={placeList().length}>
              <Places list={placeList()} />
            </Show>

            <Show when={funding(e(), sh()).length}>
              <LinkCard label={t('episode.support')} links={funding(e(), sh())} />
            </Show>

            <Show when={contentLinks(e().meta).length}>
              <LinkCard label={t('episode.links')} links={contentLinks(e().meta)} />
            </Show>

            <Show when={marks().length}>
              <Bookmarks list={marks()} chapterAt={chapterAt} onPlay={(t) => playAt(e(), t)} onRemove={unmark} />
            </Show>

            <Show when={rows().length}>
              <Details rows={rows()} />
            </Show>

            <Show when={recs().length}>
              <Label>{t('episode.recommendedBy', { show: e().show_title })}</Label>
              <ShowTiles list={recs()} />
            </Show>

            <Show when={person() !== null && people()[person()!]}>
              <PersonSheet person={people()[person()!]} index={person()!} here={e()} onClose={() => setPerson(null)} />
            </Show>
            <Show when={more()}>
              <MoreSheet ep={e()} state={state()} show={sh()} webpage={safeUrl(e().link)} onClose={() => setMore(false)} />
            </Show>
          </>
        )}
      </Show>
    </div>
  );
}
