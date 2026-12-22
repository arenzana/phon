// SPDX-License-Identifier: AGPL-3.0-or-later
// The share sheets (design canvas ShareFlow, ShareFlowPhone.dc.html):
// the player's share options (step 2) and the card preview (step 4): the card
// exactly as others will see it, the format (Link 1200 × 630, Square, Story),
// the look, and Share, which makes the /s/ link and hands it to the system
// share sheet with the image. Phone: a bottom sheet; wide: a centred dialog.
// Rendered once by App (ShareHost).
import { For, Show, createEffect, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import type { JSX } from '@solidjs/web';
import { Portal } from '@solidjs/web';
import { me, showToast, themePair } from '../state';
import { navigate } from '../router';
import { position } from '../player';
import { episodeArt } from '../art';
import { clock } from '../format';
import { THEMES, resolveTheme } from '../theme';
import { openClip } from '../clipshare';
import { setCard } from './FloatingPlayer';
import {
  DIMS, altText, cardFile, closeShare, closeShareOptions, createBody, createShare, epOf, handOff, openShare, options, previewUrl,
  shareError, shareTitle, sheet, sheetTitle,
  type CardFormat, type CreatedShare, type Look, type ShareOpen, type ShareRequest,
} from '../share';
import type { Episode } from '../api';
import { t, type PlainKey } from '../i18n';
import { secs } from '../i18n/fmt';
import { MIN, MAX, mmss } from '../clip';

const isWide = () => document.documentElement.getAttribute('data-layout') === 'wide';
const appDark = () => THEMES[resolveTheme(me()?.theme ?? 'system', themePair(me()))].dark;

const FOCUSABLE = 'button:not([disabled]), a[href], select:not([disabled]), input:not([disabled]), [tabindex]:not([tabindex="-1"])';

/** The sheet's frame: backdrop, panel, Escape, a tap outside, and focus kept inside. */
function Frame(p: { label: string; onClose: () => void; phoneTop?: number; children: JSX.Element }) {
  let panel!: HTMLElement;
  const prev = document.activeElement as HTMLElement | null;
  // Capture on window: this sheet can sit over the clip editor or the player card, which also close on Escape.
  const key = (e: KeyboardEvent) => {
    // Modal: keys go no further than here (the clip popover under it takes Space for its preview);
    // default actions (Space or Enter on a button, a select's arrows) still happen.
    e.stopPropagation();
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); p.onClose(); return; }
    if (e.key !== 'Tab') return;
    const els = [...panel.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((el) => el.offsetParent !== null);
    if (!els.length) { e.preventDefault(); panel.focus(); return; }
    const first = els[0], last = els[els.length - 1], at = document.activeElement;
    if (e.shiftKey && (at === first || at === panel || !panel.contains(at))) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && (at === last || !panel.contains(at))) { e.preventDefault(); first.focus(); }
  };
  onSettled(() => { window.addEventListener('keydown', key, true); panel.focus(); });
  onCleanup(() => { window.removeEventListener('keydown', key, true); prev?.focus?.(); });
  const wide = isWide();
  const bg = 'color-mix(in srgb, var(--bg) 45%, var(--card))';
  return (
    <Portal>
      <div style="position: fixed; inset: 0; z-index: 80; font-family: var(--sans); color: var(--ink)">
        <div aria-hidden="true" onClick={p.onClose} style="position: absolute; inset: 0; background: rgba(23,21,26,0.4); animation: ep-fade 0.18s ease-out" />
        <section ref={panel} role="dialog" aria-modal="true" aria-label={p.label} tabindex="-1" class="hs"
          style={wide
            ? `position: absolute; left: 50%; top: 50%; transform: translate(-50%, -50%); width: 420px; max-height: calc(100% - 48px); overflow-y: auto; box-sizing: border-box; border-radius: 28px; background: ${bg}; padding: 18px 18px 20px; box-shadow: 0 40px 90px -20px rgba(10,14,26,0.45); outline: none; animation: ep-fade 0.15s ease-out`
            : `position: absolute; left: 0; right: 0; ${p.phoneTop !== undefined ? `top: calc(${p.phoneTop}px + var(--safe-top));` : 'max-height: 92%;'} bottom: 0; max-width: 560px; margin: 0 auto; overflow-y: auto; overscroll-behavior: contain; box-sizing: border-box; border-radius: 30px 30px 0 0; background: ${bg}; padding: 10px 18px calc(18px + var(--safe-bottom)); box-shadow: 0 -10px 30px -16px rgba(23,21,26,0.35); outline: none; animation: ep-sheet-up 0.22s ease-out`}>
          <Show when={!wide}><div aria-hidden="true" style="width: 36px; height: 5px; border-radius: 3px; background: var(--soft2); margin: 0 auto" /></Show>
          {p.children}
        </section>
      </div>
    </Portal>
  );
}

const ICON = {
  link: 'M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1',
  clock: 'M12 21a9 9 0 1 0 0-18a9 9 0 1 0 0 18zM12 7v5l3 2',
  scissors: 'M6 9a3 3 0 1 0 0-6a3 3 0 1 0 0 6zM6 21a3 3 0 1 0 0-6a3 3 0 1 0 0 6zM8.5 7.5L20 19M8.5 16.5L20 5',
  quote: 'M7 17c-2 0-3-1.5-3-3.5C4 10 6 7.5 9 6.5M15 17c-2 0-3-1.5-3-3.5C12 10 14 7.5 17 6.5',
  show: 'M4 5h16v14H4zM8 9h8M8 13h5',
};
export const SHARE_ICON = 'M12 15V3M7.5 7.5L12 3l4.5 4.5M5 12v7a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-7';
const Glyph = (p: { d: string; size: number; width?: number }) => (
  <svg width={p.size} height={p.size} viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width={p.width ?? 2} stroke-linecap="round" stroke-linejoin="round"><path d={p.d} /></svg>
);

// ---- step 2: the player's share options ----

function OptionsSheet(p: { ep: Episode; at: number }) {
  const at = p.at;
  const [fromHere, setFromHere] = createSignal(at >= 1); // on by default from the player
  const host = location.host;
  const toTranscript = () => {
    closeShareOptions();
    if (isWide() && !location.pathname.startsWith('/player')) setCard({ pane: 'transcript', collapsed: false });
    else navigate('/player/transcript', { replace: location.pathname.startsWith('/player') });
    showToast({ text: t('share.toast.selectPassage') });
  };
  const row = (i: number) => `min-height: 60px; width: 100%; padding: 10px 14px; box-sizing: border-box; display: flex; align-items: center; gap: 12px; border: 0; border-top: ${i ? '1px solid var(--line)' : '0'}; background: none; font: inherit; color: var(--ink); text-align: left; cursor: pointer`;
  const tile = (d: string) => <span aria-hidden="true" style="width: 34px; height: 34px; border-radius: 10px; background: var(--bg); color: var(--accent-text); display: flex; align-items: center; justify-content: center; flex-shrink: 0"><Glyph d={d} size={18} /></span>;
  const text = (title: string, s: string) => <span style="flex: 1; min-width: 0"><span style="display: block; font-size: 16px; font-weight: 600">{title}</span><span style="display: block; font-size: 12.5px; line-height: 1.35; color: var(--sub)">{s}</span></span>;
  const chev = () => <svg width="14" height="14" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="var(--faint)" stroke-width="2.4" stroke-linecap="round"><path d="M9 5l7 7-7 7" /></svg>;
  const items: (() => JSX.Element)[] = [
    () => <button style={row(0)} onClick={() => openShare(fromHere() && at >= 1 ? { kind: 'moment', episode: epOf(p.ep), start: at } : { kind: 'episode', episode: epOf(p.ep) }, at >= 1 ? at : undefined)}>{tile(ICON.link)}{text(t('share.options.link'), t('share.options.link.sub', { host }))}{chev()}</button>,
  ];
  if (at >= 1) items.push(() => (
    <button role="switch" aria-checked={fromHere() ? 'true' : 'false'} style={row(1)} onClick={() => setFromHere(!fromHere())}>
      {tile(ICON.clock)}{text(t('share.options.startAt', { time: clock(at) }), t('share.options.startAt.sub'))}
      <span aria-hidden="true" class={{ acc: fromHere() }} style={`width: 46px; height: 28px; border-radius: 14px; background: ${fromHere() ? 'var(--accent)' : 'var(--soft2)'}; display: flex; align-items: center; justify-content: ${fromHere() ? 'flex-end' : 'flex-start'}; padding: 2px; box-sizing: border-box; flex-shrink: 0`}><span style={`width: 24px; height: 24px; border-radius: 12px; background: ${fromHere() ? 'var(--knob-on)' : 'var(--card)'}; box-shadow: 0 1px 3px rgba(0,0,0,0.2)`} /></span>
    </button>
  ));
  if (p.ep.has_audio) items.push(() => <button style={row(1)} onClick={() => { closeShareOptions(); void openClip(position()); }}>{tile(ICON.scissors)}{text(t('share.options.clip'), t('share.options.clip.sub', { min: secs(MIN), max: mmss(MAX) }))}{chev()}</button>);
  items.push(
    () => <button style={row(1)} onClick={toTranscript}>{tile(ICON.quote)}{text(t('share.options.quote'), t('share.options.quote.sub'))}{chev()}</button>,
    () => <button style={row(1)} onClick={() => openShare({ kind: 'show', show: { id: p.ep.show_id, title: p.ep.show_title }, episode: epOf(p.ep) })}>{tile(ICON.show)}{text(t('share.options.show'), p.ep.show_title)}{chev()}</button>,
  );
  return (
    <Frame label={t('share.options.title')} onClose={closeShareOptions}>
      <div style="margin-top: 14px; display: flex; gap: 12px; align-items: center">
        <img src={episodeArt(p.ep.id, 52)} alt="" style="width: 52px; height: 52px; border-radius: 12px; object-fit: cover; flex-shrink: 0; background: var(--soft)" />
        <div style="min-width: 0; flex: 1">
          <div class="ellipsis" style="font-size: 12.5px; color: var(--sub)">{p.ep.show_title}</div>
          <div class="ellipsis" style="font-family: var(--serif); font-size: 19px; font-weight: 600">{p.ep.title}</div>
        </div>
        <button aria-label={t('common.close')} onClick={closeShareOptions} style="width: 32px; height: 32px; border-radius: 16px; border: 0; background: var(--soft); color: var(--sub); display: flex; align-items: center; justify-content: center; padding: 0; cursor: pointer; flex-shrink: 0">
          <Glyph d="M6.5 6.5l11 11M17.5 6.5l-11 11" size={13} width={2.8} />
        </button>
      </div>
      <h2 style="margin: 16px 0 0; font-size: 13px; font-weight: 700; letter-spacing: 1px; text-transform: uppercase; color: var(--sub)">{t('share.options.heading')}</h2>
      <div style="margin-top: 8px; border-radius: 18px; background: var(--card); overflow: hidden">
        <For each={items}>{(it) => it()}</For>
      </div>
    </Frame>
  );
}

// ---- step 4: the card preview ----

const FORMATS: { id: CardFormat; label: PlainKey; name: PlainKey }[] = [
  { id: 'og', label: 'share.format.link', name: 'share.format.a11y.link' },
  { id: 'square', label: 'share.format.square', name: 'share.format.a11y.square' },
  { id: 'story', label: 'share.format.story', name: 'share.format.a11y.story' },
];
const LOOKS: { id: Look; label: PlainKey }[] = [{ id: 'light', label: 'share.look.light' }, { id: 'dark', label: 'share.look.dark' }, { id: 'app', label: 'share.look.app' }];

/** The preview's box on screen, for a format, in a sheet `w` wide. */
function box(f: CardFormat, w: number): [number, number] {
  const [cw, ch] = DIMS[f];
  if (f === 'og') return [w, Math.round((w * ch) / cw)];
  if (f === 'square') { const s = Math.min(300, w); return [s, s]; }
  const h = 360;
  return [Math.round((h * cw) / ch), h];
}

function PreviewSheet(p: { o: ShareOpen }) {
  const base = p.o.req;
  const quote = base.kind === 'quote', clip = base.kind === 'clip';
  const episodic = base.kind === 'episode' || base.kind === 'moment';
  const [format, setFormat] = createSignal<CardFormat>(quote ? 'square' : 'og');
  const [look, setLook] = createSignal<Look>('light');
  const [fromAt, setFromAt] = createSignal(base.kind === 'moment');
  const [withSpeaker, setWithSpeaker] = createSignal(!!base.speaker);
  const theme = () => (look() === 'app' ? (appDark() ? 'dark' : 'light') : look()) as 'light' | 'dark';
  const at = p.o.at ?? base.start;
  const req = createMemo<ShareRequest>(() => {
    if (episodic) return fromAt() && at !== undefined ? { ...base, kind: 'moment', start: at } : { ...base, kind: 'episode', start: undefined };
    if (quote) return { ...base, speaker: withSpeaker() ? base.speaker : undefined };
    return base;
  });
  const url = createMemo(() => previewUrl(req(), format(), theme()));
  const [img, setImg] = createSignal<'loading' | 'ready' | 'failed'>('loading');
  createEffect(url, () => { setImg('loading'); });

  // Making the share: once per what is shared and its look (a cancelled system sheet reuses it).
  const made = new Map<string, CreatedShare>();
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [ready, setReady] = createSignal<{ s: CreatedShare; file: File | null } | null>(null);
  createEffect(url, () => { setError(''); setReady(null); }, { defer: true });
  const finish = (how: string) => { if (how === 'shared' || how === 'copied') closeShare(); };
  const share = async () => {
    if (busy()) return;
    const r = ready();
    if (r) { // the browser wanted a fresh tap
      try { const how = await handOff(r.s, r.file, shareTitle(req())); if (how !== 'tap') { setReady(null); finish(how); } } catch { setError(t('share.error.failed')); }
      return;
    }
    setBusy(true); setError('');
    try {
      const k = JSON.stringify(createBody(req(), theme()));
      const s = made.get(k) ?? await createShare(req(), theme());
      made.set(k, s);
      const file = await cardFile(s, format());
      const how = await handOff(s, file, shareTitle(req()));
      if (how === 'tap') setReady({ s, file }); else finish(how);
    } catch (e) {
      setError(shareError(e));
    } finally { setBusy(false); }
  };

  const w = isWide() ? 384 : Math.min(354, innerWidth - 36);
  const dims = () => box(format(), w);
  const NOTES = {
    quote: 'share.note.quote', clip: 'share.note.clip', show: 'share.note.show', episode: 'share.note.episode', moment: 'share.note.moment',
  } as const;
  const note = () => t(NOTES[req().kind]);

  const rowStyle = (i: number) => `min-height: 48px; width: 100%; padding: 8px 14px; box-sizing: border-box; display: flex; align-items: center; justify-content: space-between; gap: 10px; border: 0; border-top: ${i ? '1px solid var(--line)' : '0'}; background: none; font: inherit; color: var(--ink); text-align: left`;
  const rows: (() => JSX.Element)[] = [];
  if (clip) rows.push(() => <div style={rowStyle(0)}><span style="font-size: 15px; font-weight: 600">{t('share.preview.range')}</span><span style="font-size: 15px; color: var(--sub); font-variant-numeric: tabular-nums">{t('share.preview.rangeValue', { from: clock(base.start ?? 0), to: clock(base.end ?? 0) })}</span></div>);
  rows.push(() => (
    <label style={rowStyle(clip ? 1 : 0) + '; cursor: pointer; position: relative'}>
      <span style="font-size: 15px; font-weight: 600">{t('share.preview.look')}</span>
      <select aria-label={t('share.preview.look')} value={look()} onChange={(e) => setLook(e.currentTarget.value as Look)}
        style="appearance: none; -webkit-appearance: none; border: 0; background: none; font: inherit; font-size: 15px; color: var(--sub); text-align: right; text-align-last: right; padding: 0 2px; cursor: pointer; outline-offset: 2px">
        <For each={LOOKS}>{(l) => <option value={l.id}>{t(l.label)}</option>}</For>
      </select>
    </label>
  ));
  if (episodic && at !== undefined) rows.push(() => (
    <button role="switch" aria-checked={fromAt() ? 'true' : 'false'} onClick={() => setFromAt(!fromAt())} style={rowStyle(1) + '; cursor: pointer'}>
      <span style="font-size: 15px; font-weight: 600">{t('share.preview.startsAtTime', { time: clock(at) })}</span>
      <span style="font-size: 15px; color: var(--sub)">{fromAt() ? t('share.preview.on') : t('share.preview.off')}</span>
    </button>
  ));
  if (quote && base.start !== undefined) rows.push(() => (
    <div style={rowStyle(1)}><span style="font-size: 15px; font-weight: 600">{t('share.preview.startsAt')}</span><span style="font-size: 15px; color: var(--sub); font-variant-numeric: tabular-nums">{clock(base.start!)}</span></div>
  ));
  if (quote) rows.push(() => (
    <button role="switch" aria-checked={withSpeaker() ? 'true' : 'false'} disabled={!base.speaker} onClick={() => setWithSpeaker(!withSpeaker())} style={rowStyle(1) + `; cursor: ${base.speaker ? 'pointer' : 'default'}`}>
      <span><span style={`display: block; font-size: 15px; font-weight: 600; color: ${base.speaker ? 'var(--ink)' : 'var(--faint)'}`}>{t('share.preview.speaker')}</span>
        <span style="display: block; font-size: 12px; color: var(--faint)">{base.speaker ?? t('share.preview.speaker.none')}</span></span>
      <span style="font-size: 15px; color: var(--sub)">{withSpeaker() ? t('share.preview.on') : t('share.preview.off')}</span>
    </button>
  ));

  return (
    <Frame label={sheetTitle(base.kind)} onClose={closeShare} phoneTop={56}>
      <div style="margin-top: 12px; display: flex; justify-content: space-between; align-items: center">
        <button onClick={closeShare} style="height: 32px; width: 64px; padding: 0; border: 0; background: none; font: inherit; font-size: 16px; color: var(--sub); text-align: left; cursor: pointer">{t('common.cancel')}</button>
        <h2 style="margin: 0; font-size: 17px; font-weight: 700">{sheetTitle(base.kind)}</h2>
        <span style="width: 64px" />
      </div>
      <div style="margin-top: 14px; display: flex; justify-content: center">
        <div style={`position: relative; width: ${dims()[0]}px; height: ${dims()[1]}px; border-radius: 16px; overflow: hidden; background: var(--soft); box-shadow: 0 18px 36px -18px rgba(23,21,26,0.45), 0 0 0 1px color-mix(in srgb, var(--ink) 8%, transparent); transition: width .2s, height .2s`}>
          <img src={url()} alt={altText(req())} onLoad={() => setImg('ready')} onError={() => setImg('failed')}
            style={`display: block; width: 100%; height: 100%; object-fit: cover; opacity: ${img() === 'ready' ? 1 : 0}; transition: opacity .15s`} />
          <Show when={img() !== 'ready'}>
            <div aria-hidden={img() === 'loading' ? 'true' : undefined} style="position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; padding: 16px; text-align: center; font-size: 13px; line-height: 1.4; color: var(--faint)">
              <Show when={img() === 'failed'} fallback={<span style="animation: ep-fade 0.9s ease-in-out infinite alternate; width: 40%; height: 8px; border-radius: 4px; background: var(--soft2)" />}>
                {t('share.preview.unavailable')}
              </Show>
            </div>
          </Show>
        </div>
      </div>
      <div role="radiogroup" aria-label={t('share.format')} style="margin-top: 16px; height: 36px; padding: 3px; box-sizing: border-box; border-radius: 12px; background: var(--soft2); display: flex">
        <For each={FORMATS}>{(f) => (
          <button role="radio" aria-checked={format() === f.id ? 'true' : 'false'} aria-label={t(f.name)} onClick={() => setFormat(f.id)}
            style={`flex: 1; border: 0; border-radius: 9px; padding: 0; display: flex; align-items: center; justify-content: center; font: inherit; font-size: 14px; font-weight: 600; color: var(--ink); cursor: pointer; background: ${format() === f.id ? 'var(--card)' : 'transparent'}; box-shadow: ${format() === f.id ? '0 1px 3px rgba(23,21,26,0.18)' : 'none'}`}>{t(f.label)}</button>
        )}</For>
      </div>
      <div style="margin-top: 12px; border-radius: 16px; background: var(--card); overflow: hidden">
        <For each={rows}>{(r) => r()}</For>
      </div>
      <Show when={error()}>
        <div role="alert" style="margin-top: 12px; display: flex; gap: 8px; align-items: flex-start; font-size: 14px; line-height: 1.4; color: var(--ink)">
          <span style="color: #C23A22; flex-shrink: 0; margin-top: 1px"><Glyph d="M12 8v5M12 16.5h.01M10.3 3.9L2.6 17.5a2 2 0 0 0 1.7 3h15.4a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z" size={16} /></span>
          <span>{error()}</span>
        </div>
      </Show>
      <button class="acc" onClick={() => void share()} disabled={busy()} aria-busy={busy() ? 'true' : 'false'}
        style={`margin-top: 14px; width: 100%; height: 52px; border-radius: 26px; border: 0; background: var(--accent); color: var(--on-accent); display: flex; align-items: center; justify-content: center; gap: 8px; font: inherit; font-size: 17px; font-weight: 700; cursor: ${busy() ? 'default' : 'pointer'}; opacity: ${busy() ? 0.7 : 1}`}>
        {busy() ? t('share.preview.making') : ready() ? <><Glyph d={SHARE_ICON} size={18} />{t('share.preview.share')}</> : t('share.preview.shareEllipsis')}
      </button>
      <div style="margin-top: 10px; font-size: 12px; line-height: 1.45; color: var(--faint); text-align: center">{ready() ? t('share.preview.ready') : note()}</div>
    </Frame>
  );
}

/** Rendered once by App: the player's share options and the card preview. */
export function ShareHost() {
  return (
    <>
      <Show when={options()} keyed>{(o) => <OptionsSheet ep={o.ep} at={o.at} />}</Show>
      <Show when={sheet()} keyed>{(o) => <PreviewSheet o={o} />}</Show>
    </>
  );
}

// Development only: lets tools/shot.mjs open the sheets (--js "__phonShare.openShare(…)").
if (import.meta.env.DEV) (window as any).__phonShare = { openShare, openShareOptions: (ep: Episode) => import('../share').then((m) => m.openShareOptions(ep, position())) };
