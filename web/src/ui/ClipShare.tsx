// SPDX-License-Identifier: AGPL-3.0-or-later
// Share a clip: the phone sheet (design canvas ClipSheet: edit → Next →
// format → rendering, or the error) and the desktop popover next to the Now
// Playing card's bar (ClipWeb.dc.html). Rendered once by App.
import { For, Match, Show, Switch, createEffect, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import { Portal } from '@solidjs/web';
import { chapterAt, current, length } from '../player';
import { me, showToast } from '../state';
import { route } from '../router';
import { episodeArt } from '../art';
import { DEFAULT_ACCENT, THEMES, resolveTheme } from '../theme';
import { tones } from '../screens/player/palette';
import { peaks } from '../waveform';
import { estimate, lengthLabel, mmss, type Clip } from '../clip';
import {
  ClipError, closeClip, deliver, pressAt, previewing, renderClip, session, startClip, startPreview, stopPreview,
  type ClipSession, type Format,
} from '../clipshare';
import { ClipEditor } from './ClipEditor';
import { epOf, openShare } from '../share';
import { Waveform } from './Waveform';
import { t, type PlainKey } from '../i18n';
import { pct, secs } from '../i18n/fmt';

const isHex = (s?: string) => !!s && /^#[0-9a-f]{6}$/i.test(s);
const rgb = (h: string) => { const n = parseInt(h.slice(1), 16); return [n >> 16, (n >> 8) & 255, n & 255]; };
const lum = (h: string) => { const c = rgb(h).map((v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }); return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2]; };
const contrast = (a: string, b: string) => { const x = lum(a), y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };

/** The clip UI's colours: the browsing theme, with the episode's tint as the
 *  accent (light theme: the tint's background when the palette is dark; dark
 *  theme: the tint's accent), as the artboards. */
function clipTheme(s: ClipSession) {
  const t = THEMES[resolveTheme(me()?.theme ?? 'system')];
  const p = s.ep.palette;
  const has = !!p && isHex(p.background) && isHex(p.accent) && isHex(p.ink);
  const cands = has ? (t.dark ? [p!.accent, p!.ink, p!.background] : p!.dark ? [p!.background, p!.accent, p!.ink] : [p!.accent, p!.ink, p!.background]) : [];
  const accent = cands.find((c) => contrast(c, t.card) >= 3) ?? (isHex(me()?.accent) ? me()!.accent : DEFAULT_ACCENT);
  const ons = has ? [p!.background, p!.ink] : [];
  ons.push('#FFFFFF', '#17151A');
  const on = ons.find((c) => contrast(c, accent) >= 4.5) ?? '#FFFFFF';
  const tint = has ? p!.background : accent;
  return {
    dark: t.dark, accent, tint,
    vars: `--ink:${t.ink};--sub:${t.sub};--faint:${t.faint};--soft:${t.soft};--soft2:${t.soft2};--card:${t.card};`
      + `--c-accent:${accent};--c-on:${on};--c-veil:color-mix(in srgb, ${t.soft} ${t.dark ? 74 : 72}%, transparent);`
      + `--edge:${t.dark ? 'rgba(255,255,255,0.07)' : 'rgba(23,21,26,0.06)'};`,
    sheet: `linear-gradient(180deg, color-mix(in srgb, ${tint} ${t.dark ? 22 : 8}%, ${t.card}) 0%, ${t.card} 38%)`,
    pop: `linear-gradient(180deg, color-mix(in srgb, ${tint} ${t.dark ? 18 : 6}%, ${t.card}) 0%, ${t.card} 40%)`,
  };
}

type Step = 'edit' | 'format' | 'rendering' | 'error' | 'ready';

/** The state both layouts share: the clip, the format, the render and the share. */
function flow(s: () => ClipSession) {
  // The transcript arrives after the editor opens: the default clip snaps to it then, unless already edited.
  const initial = createMemo(() => startClip(s()), { equals: (a, b) => a.start === b.start && a.end === b.end });
  const [edited, setEdited] = createSignal<Clip | null>(null);
  const clip = () => edited() ?? initial();
  const setClip = (c: Clip) => { setEdited(c); if (previewing()) stopPreview(); };
  const [format, setFormat] = createSignal<Format>('square');
  const [capChoice, setCapChoice] = createSignal<boolean | null>(null);
  const hasTr = () => s().sents.length > 0;
  const capsAllowed = () => hasTr() && format() !== 'audio';
  const captions = () => capsAllowed() && (capChoice() ?? true);
  const [step, setStep] = createSignal<Step>('edit');
  const [progress, setProgress] = createSignal(0);
  const [error, setError] = createSignal('');
  let ctrl: AbortController | null = null, tick = 0, ready: File | null = null, back: Step = 'edit';

  const finish = (how: 'shared' | 'saved') => {
    closeClip();
    if (how === 'saved') showToast({ text: t('share.clip.toast.saved') });
  };
  const share = async (from: Step) => {
    back = from;
    stopPreview();
    setStep('rendering'); setProgress(0); setError('');
    ctrl = new AbortController();
    const t0 = performance.now(), c = clip(), len = c.end - c.start, audioOnly = format() === 'audio';
    clearInterval(tick);
    tick = window.setInterval(() => setProgress(estimate((performance.now() - t0) / 1000, len, audioOnly)), 100);
    try {
      const file = await renderClip(s().ep, c, format(), captions(), ctrl.signal);
      clearInterval(tick); setProgress(100);
      const how = await deliver(file);
      if (how === 'tap') { ready = file; setStep('ready'); } else finish(how);
    } catch (e: any) {
      clearInterval(tick);
      if (e?.name === 'AbortError') { setStep(back); return; }
      setError(e instanceof ClipError ? e.message : t('share.clip.error.retry'));
      setStep('error');
    } finally { ctrl = null; }
  };
  const shareReady = async () => {
    if (!ready) return;
    try { const how = await deliver(ready); if (how !== 'tap') finish(how); } catch { setError(t('share.clip.error.retry')); setStep('error'); }
  };
  const cancel = () => ctrl?.abort();
  const togglePreview = () => (previewing() ? stopPreview() : startPreview(clip()));
  onCleanup(() => { clearInterval(tick); ctrl?.abort(); });
  // The clip as a card with a link (design canvas ShareFlowPhone, previewClip), over the editor, which stays.
  const shareCard = () => { stopPreview(); const c = clip(); openShare({ kind: 'clip', episode: epOf(s().ep), start: c.start, end: c.end }); };
  return { clip, setClip, format, setFormat, captions, capsAllowed, setCaptions: (v: boolean) => setCapChoice(v), hasTr, step, setStep, progress, error, share, shareReady, cancel, togglePreview, shareCard, back: () => back };
}

const SHARE_ICON = 'M12 15V3.5M7.5 8L12 3.5 16.5 8M5 12v7.5h14V12';
const Icon = (p: { d: string; size: number; width?: number }) => (
  <svg width={p.size} height={p.size} viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width={p.width ?? 2.2} stroke-linecap="round" stroke-linejoin="round"><path d={p.d} /></svg>
);
const closeBtn = (size: number, icon: number) => (
  <button aria-label={t('common.close')} onClick={closeClip}
    style={`width: ${size}px; height: ${size}px; border-radius: ${size / 2}px; border: 0; background: var(--soft); color: var(--sub); display: flex; align-items: center; justify-content: center; padding: 0; cursor: pointer; flex-shrink: 0`}>
    <svg width={icon} height={icon} viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.8" stroke-linecap="round"><path d="M6.5 6.5l11 11M17.5 6.5l-11 11" /></svg>
  </button>
);
const primary = 'width: 100%; height: 54px; border-radius: 27px; border: 0; background: var(--c-accent); color: var(--c-on); font: inherit; font-size: 17px; font-weight: 700; cursor: pointer; display: flex; align-items: center; justify-content: center; gap: 8px';
const quiet = 'width: 100%; height: 48px; border: 0; background: none; color: var(--sub); font: inherit; font-size: 15px; font-weight: 600; cursor: pointer';

function Rendering(p: { f: ReturnType<typeof flow> }) {
  return (
    <div style="margin-top: 18px" role="status" aria-live="polite">
      <div style="display: flex; justify-content: space-between; font-size: 14px; font-weight: 600"><span>{t('share.clip.making')}</span><span style="color: var(--sub); font-variant-numeric: tabular-nums">{pct(Math.round(p.f.progress()))}</span></div>
      <div style="height: 6px; border-radius: 3px; background: var(--soft2); margin-top: 10px; overflow: hidden"><div style={`width: ${p.f.progress()}%; height: 6px; border-radius: 3px; background: var(--c-accent); transition: width 0.1s linear`} /></div>
      <div style="display: flex; justify-content: center; margin-top: 8px"><button onClick={p.f.cancel} style="height: 44px; border: 0; background: none; color: var(--sub); font: inherit; font-size: 15px; font-weight: 600; cursor: pointer">{t('common.cancel')}</button></div>
    </div>
  );
}

function Failed(p: { f: ReturnType<typeof flow>; retryFrom: Step }) {
  return (
    <>
      <div style="display: flex; gap: 14px; align-items: flex-start; margin-top: 10px" role="alert">
        <span style="width: 44px; height: 44px; border-radius: 22px; background: var(--soft); color: #C23A22; display: flex; align-items: center; justify-content: center; flex-shrink: 0"><Icon size={22} d="M12 8v5M12 16.5h.01M10.3 3.9L2.6 17.5a2 2 0 0 0 1.7 3h15.4a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z" /></span>
        <div style="font-size: 15px; line-height: 1.45; color: var(--sub)">{p.f.error()}</div>
      </div>
      <button style={primary + '; margin-top: 22px'} onClick={() => void p.f.share(p.retryFrom)}>{t('common.retry')}</button>
      <button style={quiet + '; margin-top: 6px'} onClick={() => p.f.setStep('edit')}>{t('share.clip.backToClip')}</button>
    </>
  );
}

/** When the render outlived the tap that asked for it, the browser wants another tap to share. */
function Ready(p: { f: ReturnType<typeof flow> }) {
  return (
    <>
      <div style="font-size: 15px; line-height: 1.45; color: var(--sub); margin-top: 10px">{t('share.clip.ready')}</div>
      <button style={primary + '; margin-top: 18px'} onClick={() => void p.f.shareReady()}><Icon size={18} d={SHARE_ICON} />{t('share.clip.share')}</button>
    </>
  );
}

// ---- phone: the bottom sheet ----

function Thumb(p: { s: ClipSession; tw: number; th: number; art: number }) {
  const tn = createMemo(() => tones(p.s.ep.palette));
  const bars = [[5, 1], [9, 1], [12, 1], [7, 0], [10, 0], [4, 0], [8, 0]];
  return (
    <span aria-hidden="true" style="height: 112px; display: flex; align-items: center; justify-content: center">
      <span style={`position: relative; width: ${p.tw}px; height: ${p.th}px; border-radius: 8px; overflow: hidden; background: linear-gradient(180deg, ${tn().bg2} 0%, ${tn().bg} 70%); display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 6px`}>
        <img src={episodeArt(p.s.ep.id, p.art)} alt="" style={`width: ${p.art}px; height: ${p.art}px; border-radius: 5px; object-fit: cover`} />
        <span style={`width: ${Math.round(p.tw * 0.55)}px; height: 2px; border-radius: 1px; background: color-mix(in srgb, ${tn().ink} 70%, transparent)`} />
        <span style={`width: ${Math.round(p.tw * 0.38)}px; height: 2px; border-radius: 1px; background: color-mix(in srgb, ${tn().ink} 35%, transparent)`} />
        <span style="display: flex; gap: 2px; align-items: center; height: 12px">
          <For each={bars}>{([h, a]) => <span style={`width: 1px; height: ${h}px; background: ${a ? tn().accent : `color-mix(in srgb, ${tn().ink} 60%, transparent)`}`} />}</For>
        </span>
      </span>
    </span>
  );
}

const FORMATS: { id: Format; label: PlainKey; sub: () => string; tw: number; th: number; art: number }[] = [
  { id: 'square', label: 'share.clip.format.square', sub: () => t('share.clip.format.square.sub'), tw: 84, th: 84, art: 30 },
  { id: 'story', label: 'share.clip.format.story', sub: () => t('share.clip.format.story.sub'), tw: 60, th: 106, art: 30 },
  { id: 'audio', label: 'share.clip.format.audio', sub: () => '.m4a', tw: 84, th: 84, art: 46 },
];

function ClipSheet(p: { s: ClipSession }) {
  const th = createMemo(() => clipTheme(p.s));
  const f = flow(() => p.s);
  const w = Math.min(520, innerWidth - 40);
  let panel!: HTMLElement;
  const key = (e: KeyboardEvent) => { if (e.key === 'Escape') { e.preventDefault(); closeClip(); } };
  const prev = document.activeElement as HTMLElement | null;
  onSettled(() => { document.addEventListener('keydown', key); panel.focus(); });
  onCleanup(() => { document.removeEventListener('keydown', key); prev?.focus?.(); });
  const HEADINGS = { edit: 'share.clip.title', format: 'share.clip.format', rendering: 'share.clip.format', error: 'share.clip.failed', ready: 'share.clip.title' } as const;
  const heading = () => t(HEADINGS[f.step()]);
  const formatLike = () => f.step() === 'format' || f.step() === 'rendering';
  const summary = () => {
    const c = f.clip(), ch = chapterAt(c.start);
    return `${mmss(c.start)} – ${mmss(c.end)} · ${lengthLabel(c.end - c.start)}${ch ? ' · ' + ch.title : ''}`;
  };
  return (
    <Portal>
      <div style={`position: fixed; inset: 0; z-index: 70; ${th().vars}; font-family: var(--sans); color: var(--ink)`}>
        <div aria-hidden="true" style="position: absolute; inset: 0; background: rgba(6,12,26,0.42); animation: ep-fade 0.18s ease-out" onClick={() => f.step() !== 'rendering' && closeClip()} />
        <section ref={panel} role="dialog" aria-modal="true" aria-label={t('share.clip.title')} tabindex="-1"
          style={`position: absolute; left: 0; right: 0; bottom: 0; max-width: 560px; margin: 0 auto; max-height: 92%; overflow-y: auto; box-sizing: border-box; border-radius: 30px 30px 0 0; background: ${th().sheet}; padding: 8px 20px calc(20px + var(--safe-bottom)); box-shadow: 0 -10px 40px rgba(0,0,0,0.25); outline: none; animation: ep-sheet-up 0.22s ease-out`}>
          <div aria-hidden="true" style="width: 36px; height: 5px; border-radius: 3px; background: var(--soft2); margin: 0 auto 10px" />
          <div style="display: flex; align-items: center; gap: 10px; height: 44px">
            <Show when={formatLike()}>
              <button aria-label={t('share.clip.backToClip')} onClick={() => { f.cancel(); f.setStep('edit'); }} style="width: 36px; height: 36px; margin-left: -6px; border-radius: 18px; border: 0; background: none; color: var(--ink); display: flex; align-items: center; justify-content: center; padding: 0; cursor: pointer"><Icon size={20} width={2.4} d="M15 5l-7 7 7 7" /></button>
            </Show>
            <h2 style="margin: 0; flex: 1; font-family: var(--serif); font-size: 23px; font-weight: 600; letter-spacing: -0.2px">{heading()}</h2>
            {closeBtn(36, 14)}
          </div>
          <Switch>
            <Match when={f.step() === 'edit'}>
              <Suggestions s={p.s} f={f} onPick={() => { stopPreview(); f.setStep('format'); }} />
              <div style="margin-top: 8px; display: flex; justify-content: center">
                <ClipEditor s={p.s} clip={f.clip} setClip={f.setClip} w={w} clamp={3} previewing={previewing} ink={th().dark ? '#E8E2D9' : '#17151A'} />
              </div>
              <div style="display: flex; gap: 10px; margin-top: 18px">
                <button aria-label={previewing() ? t('share.clip.a11y.pausePreview') : t('share.clip.a11y.preview')} onClick={f.togglePreview}
                  style="width: 54px; height: 54px; border-radius: 27px; border: 0; background: var(--soft); color: var(--ink); display: flex; align-items: center; justify-content: center; padding: 0; cursor: pointer; flex-shrink: 0">
                  <Show when={previewing()} fallback={<svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><path d="M7 4.5v15l12-7.5z" /></svg>}>
                    <svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><rect x="6" y="5" width="4" height="14" rx="1.2" /><rect x="14" y="5" width="4" height="14" rx="1.2" /></svg>
                  </Show>
                </button>
                <button style={primary + '; flex: 1; width: auto'} onClick={() => { stopPreview(); f.setStep('format'); }}>{t('share.clip.next')}</button>
              </div>
            </Match>
            <Match when={formatLike()}>
              <div style="font-size: 14px; color: var(--sub); font-variant-numeric: tabular-nums; margin-top: 2px">{summary()}</div>
              <div role="radiogroup" aria-label={t('share.clip.format')} style={`display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; margin-top: 16px; opacity: ${f.step() === 'rendering' ? 0.45 : 1}`}>
                <For each={FORMATS}>{(x) => (
                  <button role="radio" aria-checked={f.format() === x.id ? 'true' : 'false'} disabled={f.step() === 'rendering'} onClick={() => f.setFormat(x.id)}
                    style={`border: 0; padding: 10px 8px 12px; border-radius: 18px; background: var(--soft); box-shadow: ${f.format() === x.id ? 'inset 0 0 0 2px var(--c-accent)' : 'none'}; color: var(--ink); font: inherit; cursor: pointer; display: flex; flex-direction: column; align-items: center; gap: 8px`}>
                    <Thumb s={p.s} tw={x.tw} th={x.th} art={x.art} />
                    <span style="font-size: 15px; font-weight: 600">{t(x.label)}</span>
                    <span style="font-size: 12px; color: var(--sub); margin-top: -6px">{x.sub()}</span>
                  </button>
                )}</For>
              </div>
              <div style={`display: flex; align-items: center; justify-content: space-between; height: 52px; margin-top: 10px; border-bottom: 1px solid var(--soft2); opacity: ${f.step() === 'rendering' ? 0.45 : 1}`}>
                <span style="display: flex; flex-direction: column"><span style="font-size: 16px; font-weight: 600">{t('share.clip.captions')}</span>
                  <span style="font-size: 12px; color: var(--sub)">{!f.hasTr() ? t('share.clip.captions.needsTranscript') : f.format() === 'audio' ? t('share.clip.captions.videoOnly') : t('share.clip.captions.fromTranscript')}</span></span>
                <button role="switch" aria-checked={f.captions() ? 'true' : 'false'} aria-label={t('share.clip.captions')} disabled={!f.capsAllowed() || f.step() === 'rendering'} onClick={() => f.setCaptions(!f.captions())}
                  style={`width: 50px; height: 30px; border-radius: 15px; border: 0; padding: 0; background: ${f.captions() ? 'var(--c-accent)' : 'var(--soft2)'}; position: relative; flex-shrink: 0; cursor: ${f.capsAllowed() ? 'pointer' : 'default'}`}>
                  <span style={`position: absolute; top: 3px; left: ${f.captions() ? 23 : 3}px; width: 24px; height: 24px; border-radius: 12px; background: #FFFFFF; box-shadow: 0 1px 3px rgba(0,0,0,0.25); transition: left 0.15s`} />
                </button>
              </div>
              <Show when={f.step() === 'format'} fallback={<Rendering f={f} />}>
                <button style={primary + '; margin-top: 18px'} onClick={() => void f.share('format')}><Icon size={18} d={SHARE_ICON} />{t('share.clip.share')}</button>
                <button style={quiet + '; margin-top: 6px'} onClick={f.shareCard}>{t('share.clip.asCard')}</button>
              </Show>
            </Match>
            <Match when={f.step() === 'error'}><Failed f={f} retryFrom="format" /></Match>
            <Match when={f.step() === 'ready'}><Ready f={f} /></Match>
          </Switch>
        </section>
      </div>
    </Portal>
  );
}

// ---- desktop: the popover by the Now Playing card's bar ----

function anchorRect(): DOMRect | null {
  for (const el of document.querySelectorAll<HTMLElement>('[data-clip-anchor]')) {
    const r = el.getBoundingClientRect();
    if (r.width > 0 && r.height > 0) return r;
  }
  return null;
}

function ClipPopover(p: { s: ClipSession; anchor: DOMRect }) {
  const th = createMemo(() => clipTheme(p.s));
  const f = flow(() => p.s);
  const [h, setH] = createSignal(560);
  let panel!: HTMLElement;
  const prev = document.activeElement as HTMLElement | null;
  const key = (e: KeyboardEvent) => {
    if (e.key === 'Escape') { e.preventDefault(); closeClip(); return; }
    if (e.key === ' ' && f.step() === 'edit') {
      const tg = e.target instanceof Element ? e.target : null;
      if (tg && (tg.closest('input, textarea, [role="radio"]') || (tg.tagName === 'BUTTON' && tg.getAttribute('role') !== 'slider' && panel.contains(tg)))) return;
      e.preventDefault();
      f.togglePreview();
    }
  };
  onSettled(() => {
    document.addEventListener('keydown', key);
    panel.focus();
    const ro = new ResizeObserver(() => setH(panel.offsetHeight));
    ro.observe(panel);
    return () => ro.disconnect();
  });
  onCleanup(() => { document.removeEventListener('keydown', key); prev?.focus?.(); });
  const mid = () => p.anchor.top + p.anchor.height / 2;
  const top = () => Math.max(12, Math.min(mid() - 277, innerHeight - h() - 12));
  const right = () => innerWidth - (p.anchor.left - 30);
  const arrow = () => Math.max(20, Math.min(h() - 38, mid() - top() - 9));
  return (
    <Portal>
      <div style={`${th().vars}; font-family: var(--sans); color: var(--ink)`}>
        <div aria-hidden="true" style={`position: fixed; z-index: 69; left: ${p.anchor.left - 8}px; top: ${mid() - 14}px; width: ${p.anchor.width + 16}px; height: 28px; border-radius: 14px; box-shadow: 0 0 0 2px var(--c-accent), 0 8px 24px rgba(0,0,0,0.18); pointer-events: none`} />
        <section ref={panel} role="dialog" aria-label={t('share.clip.title')} tabindex="-1"
          style={`position: fixed; z-index: 70; right: ${right()}px; top: ${top()}px; width: 520px; max-height: calc(100vh - 24px); box-sizing: border-box; padding: 18px 24px 22px; border-radius: 24px; background: ${th().pop}; box-shadow: 0 40px 90px -20px rgba(10,14,26,0.45), 0 0 0 1px var(--edge); outline: none; animation: ep-fade 0.15s ease-out`}>
          <div aria-hidden="true" style={`position: absolute; right: -9px; top: ${arrow()}px; width: 18px; height: 18px; transform: rotate(45deg); background: var(--card); box-shadow: 1px -1px 0 var(--edge)`} />
          <div style="display: flex; align-items: center; gap: 10px; height: 40px">
            <h2 style="margin: 0; flex: 1; font-family: var(--serif); font-size: 23px; font-weight: 600; letter-spacing: -0.2px">{f.step() === 'error' ? t('share.clip.failed') : t('share.clip.title')}</h2>
            <span style="font-size: 12px; color: var(--sub)">{t('share.clip.escToClose')}</span>
            {closeBtn(32, 13)}
          </div>
          <Switch>
            <Match when={f.step() === 'error'}><Failed f={f} retryFrom="edit" /></Match>
            <Match when={f.step() === 'ready'}><Ready f={f} /></Match>
            <Match when>
              <div style={`margin-top: 10px; ${f.step() === 'rendering' ? 'opacity: 0.45; pointer-events: none' : ''}`}>
                <Suggestions s={p.s} f={f} />
                <ClipEditor s={p.s} clip={f.clip} setClip={f.setClip} w={472} clamp={2} previewing={previewing} ink={th().dark ? '#E8E2D9' : '#17151A'} />
              </div>
              <div style={`display: flex; align-items: center; gap: 12px; margin-top: 16px; ${f.step() === 'rendering' ? 'opacity: 0.45; pointer-events: none' : ''}`}>
                <div role="radiogroup" aria-label={t('share.clip.format')} style="flex: 1; display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 4px; padding: 4px; border-radius: 14px; background: var(--soft)">
                  <For each={FORMATS}>{(x) => (
                    <button role="radio" aria-checked={f.format() === x.id ? 'true' : 'false'} onClick={() => f.setFormat(x.id)}
                      style={`height: 36px; border: 0; border-radius: 10px; background: ${f.format() === x.id ? 'var(--card)' : 'transparent'}; color: var(--ink); font: inherit; font-size: 14px; font-weight: 600; cursor: pointer; box-shadow: ${f.format() === x.id ? '0 1px 3px rgba(0,0,0,0.12)' : 'none'}`}>{t(x.label)}</button>
                  )}</For>
                </div>
                <label title={f.hasTr() ? undefined : t('share.clip.captions.needsTranscript')} style={`display: flex; align-items: center; gap: 8px; font-size: 14px; font-weight: 600; cursor: ${f.capsAllowed() ? 'pointer' : 'default'}; height: 44px; opacity: ${f.capsAllowed() ? 1 : 0.45}`}>
                  <input type="checkbox" checked={f.captions()} disabled={!f.capsAllowed()} onChange={(e) => f.setCaptions(e.currentTarget.checked)} style={`width: 18px; height: 18px; accent-color: ${th().accent}; margin: 0`} />{t('share.clip.captions')}
                </label>
              </div>
              <Show when={f.step() === 'rendering'} fallback={
                <div style="display: flex; gap: 10px; margin-top: 16px">
                  <button onClick={f.togglePreview} aria-keyshortcuts="Space" style="height: 46px; padding: 0 18px; border-radius: 23px; border: 0; background: var(--soft); color: var(--ink); font: inherit; font-size: 15px; font-weight: 600; cursor: pointer; display: flex; align-items: center; gap: 8px">
                    <Show when={previewing()} fallback={<svg width="14" height="14" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><path d="M7 4.5v15l12-7.5z" /></svg>}>
                      <svg width="14" height="14" viewBox="0 0 24 24" aria-hidden="true" fill="currentColor"><rect x="6" y="5" width="4" height="14" rx="1.2" /><rect x="14" y="5" width="4" height="14" rx="1.2" /></svg>
                    </Show>
                    {previewing() ? t('share.clip.pause') : t('share.clip.preview')}<span style="font-size: 12px; color: var(--sub); font-weight: 500">{t('share.clip.key.space')}</span>
                  </button>
                  <span style="flex: 1" />
                  <button onClick={f.shareCard} title={t('share.clip.cardTitle')} style="height: 46px; padding: 0 18px; border-radius: 23px; border: 0; background: var(--soft); color: var(--ink); font: inherit; font-size: 15px; font-weight: 600; cursor: pointer">{t('share.clip.card')}</button>
                  <button onClick={() => void f.share('edit')} style="height: 46px; padding: 0 22px; border-radius: 23px; border: 0; background: var(--c-accent); color: var(--c-on); font: inherit; font-size: 15px; font-weight: 700; cursor: pointer; display: flex; align-items: center; gap: 8px"><Icon size={16} d={SHARE_ICON} />{t('share.clip.shareEllipsis')}</button>
                </div>
              }><Rendering f={f} /></Show>
            </Match>
          </Switch>
        </section>
      </div>
    </Portal>
  );
}

/** Rendered once by App: the sheet or the popover while a clip is being made, and the press card. */

/** The show's soundbites (podcast:soundbite), ready to share: tap one to take it. */
function Suggestions(p: { s: ClipSession; f: { clip: () => Clip; setClip: (c: Clip) => void }; onPick?: () => void }) {
  const len = (b: Clip) => secs(Math.round(b.end - b.start));
  const on = (b: Clip) => Math.abs(p.f.clip().start - b.start) < 0.5 && Math.abs(p.f.clip().end - b.end) < 0.5;
  return (
    <Show when={p.s.bites.length}>
      <div style="font-size: 12px; font-weight: 700; letter-spacing: 0.6px; text-transform: uppercase; color: var(--sub); margin: 6px 2px 8px">{t('share.clip.suggested')}</div>
      <div class="hs" role="list" style="display: flex; gap: 8px; overflow-x: auto; margin-bottom: 6px; padding-bottom: 2px">
        <For each={p.s.bites}>{(b) => (
          <button role="listitem" aria-pressed={on(b) ? 'true' : 'false'} aria-label={t('share.clip.a11y.soundbite', { title: b.title || t('share.clip.soundbite'), time: clockOf(b.start), length: len(b) })}
            onClick={() => { p.f.setClip({ start: b.start, end: b.end }); p.onPick?.(); }}
            style={`flex-shrink: 0; max-width: 240px; min-height: 44px; padding: 8px 14px; border-radius: 14px; border: 0; cursor: pointer; font: inherit; text-align: left; background: ${on(b) ? 'var(--c-accent)' : 'var(--soft)'}; color: ${on(b) ? 'var(--c-on)' : 'var(--ink)'}`}>
            <div class="ellipsis" style="font-size: 14px; font-weight: 600">{b.title || t('share.clip.soundbite')}</div>
            <div style="font-size: 12px; opacity: 0.75; font-variant-numeric: tabular-nums">{clockOf(b.start)} · {len(b)}</div>
          </button>
        )}</For>
      </div>
    </Show>
  );
}
const clockOf = (t: number) => { const s = Math.floor(t); return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`; };

export function ClipHost() {
  const [anchor, setAnchor] = createSignal<DOMRect | null>(null);
  const place = (onPlayer = route().startsWith('/player')) => setAnchor(innerWidth >= 1200 && !onPlayer ? anchorRect() : null);
  // Placed when a session opens (and on resize), where the route is then.
  createEffect(() => ({ id: session()?.ep.id, onPlayer: route().startsWith('/player') }), ({ id, onPlayer }, prev) => {
    if (!prev || prev.id !== id) place(onPlayer);
  });
  const onResize = () => session() && place();
  addEventListener('resize', onResize);
  onCleanup(() => removeEventListener('resize', onResize));
  return (
    <>
      <Show when={pressAt() !== null}><PressOverlay at={pressAt()!} /></Show>
      {/* Not keyed: the session changes when its transcript arrives, and the editor keeps its clip. */}
      <Show when={session()}>
        {(s) => <Show when={anchor()} fallback={<ClipSheet s={s()} />}>{(a) => <ClipPopover s={s()} anchor={a()} />}</Show>}
      </Show>
    </>
  );
}


/** While the finger is still down after the long press: the bar, magnified,
 *  around the press (design canvas ClipSheet, press). Release opens the sheet. */
function PressOverlay(p: { at: number }) {
  const tn = createMemo(() => tones(current()?.palette));
  const dur = () => length() || current()?.duration || 0;
  const from = () => Math.max(0, p.at - 92), to = () => Math.min(dur(), p.at + 112);
  const zp = createMemo(() => {
    const all = peaks(), d = dur();
    if (all.length < 2 || d <= 0) return [];
    const out: number[] = [];
    for (let i = 0; i < 100; i++) {
      const x = ((from() + ((to() - from()) * i) / 99) / d) * (all.length - 1), a = Math.floor(x), b = Math.min(all.length - 1, a + 1), k = x - a;
      out.push(all[a] * (1 - k) + all[b] * k);
    }
    return out;
  });
  const pct = (s: number) => ((s - from()) / Math.max(1, to() - from())) * 100;
  const w = Math.min(350, innerWidth - 40);
  return (
    <Portal>
      <div aria-hidden="true" style="position: fixed; inset: 0; z-index: 70; pointer-events: none">
        <div style="position: absolute; inset: 0; background: rgba(6,12,26,0.38); animation: ep-fade 0.15s ease-out" />
        <div style={`position: absolute; left: 10px; right: 10px; bottom: calc(112px + var(--safe-bottom)); height: 128px; max-width: 540px; margin: 0 auto; border-radius: 26px; background: ${tn().bg2}; box-shadow: 0 24px 50px -12px rgba(0,0,0,0.6), inset 0 0 0 1px rgba(255,255,255,0.07); color: ${tn().ink}; animation: ep-fade 0.15s ease-out`}>
          <div style={`position: absolute; left: 0; right: 0; top: 14px; text-align: center; font-size: 13px; font-weight: 600; color: ${tn().sub}`}>{t('share.clip.release')}</div>
          <div style={`position: absolute; left: 0; right: 0; top: 38px; height: 72px; display: flex; justify-content: center`}>
            <div style={`position: relative; width: ${w}px; height: 72px`}>
              <Waveform peaks={zp} progress={() => 1} w={w} h={72} lines={6} gap={2.6} ink={tn().ink} head="transparent" played={0.5} unplayed={0.5} live={false} />
              <div style={`position: absolute; left: ${pct(p.at - 4)}%; width: ${pct(p.at + 26) - pct(p.at - 4)}%; top: 0; height: 72px; border-radius: 10px; background: color-mix(in srgb, ${tn().accent} 16%, transparent); box-shadow: inset 2px 0 0 ${tn().accent}, inset -2px 0 0 ${tn().accent}`} />
              <div style={`position: absolute; left: calc(${pct(p.at)}% - 22px); top: 14px; width: 44px; height: 44px; border-radius: 22px; background: color-mix(in srgb, ${tn().accent} 22%, transparent); box-shadow: 0 0 0 8px color-mix(in srgb, ${tn().accent} 10%, transparent)`} />
            </div>
          </div>
          <div style={`position: absolute; left: 14px; right: 14px; bottom: 10px; display: flex; justify-content: space-between; font-size: 11px; color: ${tn().faint}; font-variant-numeric: tabular-nums`}>
            <span>{mmss(from())}</span><span style={`color: ${tn().accent}; font-weight: 700`}>{mmss(p.at)}</span><span>{mmss(to())}</span>
          </div>
        </div>
      </div>
    </Portal>
  );
}
