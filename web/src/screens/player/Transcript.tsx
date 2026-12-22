// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createEffect, createMemo, createSignal } from 'solid-js';
import { createRequest } from '../../request';
import { current, pending, position, seekTo, transcriptRev } from '../../player';
import { arrivals, keepScroll, stabilize } from '../../ui/fx';
import { del, get, put, type Transcript as T, type TranscriptSegment, type Voice } from '../../api';
import { showToast } from '../../state';
import { clock } from '../../format';
import { episodePeople } from '../../people';
import { personNamed } from '../episode/details';
import { roleName } from '../episode/people';
import { QuoteBar } from '../../ui/QuoteBar';
import { t } from '../../i18n';

/** A message with a {link} placeholder, split around it so the link can be a button. */
const around = (msg: (link: string) => string): [string, string] => { const [a, b = ''] = msg('\u0000').split('\u0000'); return [a, b]; };

// Speaker dots: the artboard's two, then more in the same light tones (text on them is #1B2540).
const DOTS = ['#AEB9FF', '#F2B37A', '#9FE0C8', '#F5A8C0', '#D7C38A', '#B9D98A'];
const initials = (name: string) => name.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0]).join('').toUpperCase();

// Transcript: follows playback, tap a line to go there. design canvas Transcript
export function Transcript() {
  // Refetched when the server says the transcript, its speakers or its name
  // fixes changed (live preparation). Unchanged lines keep their objects, so
  // only new or changed lines render again, and in place.
  let last: TranscriptSegment[] | undefined;
  let lastId = 0;
  const [data, { refetch }] = createRequest(() => ({ id: current()?.id, rev: transcriptRev() }), async ({ id }: { id?: number; rev: number }) => {
    if (!id) return null;
    const t = await get<T>(`/api/episodes/${id}/transcript`).catch(() => null);
    if (t && Array.isArray(t.segments)) {
      t.segments = stabilize(lastId === id ? last : undefined, t.segments, (_s, i) => i);
      last = t.segments; lastId = id;
    }
    return t;
  });
  // Which line had which speaker before the latest refetch: a line whose
  // speaker just arrived fades its colour bar in.
  const prevKeys = new Map<number, string>();
  let arrive = arrivals();
  createEffect(() => current()?.id, () => { prevKeys.clear(); arrive = arrivals(); }, { defer: true });
  const [find, setFind] = createSignal('');
  const segs = createMemo<TranscriptSegment[]>(() => {
    const t = data.latest;
    return Array.isArray(t?.segments) ? t!.segments.filter((s) => s.text?.trim()) : [];
  });
  const timed = () => !!data.latest?.timed;
  // Colour per speaker: by speaker_id (our transcripts) or the publisher's label.
  const key = (s: TranscriptSegment) => s.speaker_id || s.speaker || '';
  const speakers = createMemo(() => {
    const m = new Map<string, string>();
    for (const s of segs()) { const k = key(s); if (k && !m.has(k)) m.set(k, DOTS[m.size % DOTS.length]); }
    return m;
  });
  // Renaming and merging (our transcripts only: they have speaker ids). Names are per person, set per show.
  const [editing, setEditing] = createSignal<{ i: number; id: string; name: string } | null>(null);
  const others = () => (data.latest?.speakers ?? []).filter((x) => x.id !== editing()?.id);
  // Speakers named by a voice the user taught on this show (voice matching).
  // A server-numbered speaker ("Speaker 2"): by its source flag, not its English name.
  // Publisher transcripts have no ids, so their own "Speaker 2" labels are matched as data.
  const defaultNo = (s: TranscriptSegment): string | null => {
    const sp = s.speaker_id ? (data.latest?.speakers ?? []).find((x) => x.id === s.speaker_id) : undefined;
    const numbered = sp ? sp.by === 'default' : /^Speaker \d+$/.test(s.speaker ?? '');
    return numbered ? (s.speaker ?? '').match(/\d+$/)?.[0] ?? '' : null;
  };
  const byVoice = (id?: string) => !!id && (data.latest?.speakers ?? []).some((x) => x.id === id && x.by === 'voice');
  const forgetVoice = async () => {
    const ep = current(), ed = editing();
    const name = (data.latest?.speakers ?? []).find((x) => x.id === ed?.id)?.name;
    if (!ep || !ed || !name) return;
    try {
      const { voices } = await get<{ voices: Voice[] }>(`/api/voices?show=${ep.show_id}`);
      const v = voices.find((x) => x.name.toLowerCase() === name.toLowerCase());
      if (v) await del(`/api/voices/${v.id}`);
      setEditing(null);
      refetch();
      showToast({ text: t('player.transcript.forgotVoice', { name }) });
    } catch { showToast({ text: t('common.error.failed') }); }
  };
  const saveSpeaker = async (body: Record<string, string>) => {
    const ep = current(), ed = editing();
    if (!ep || !ed) return;
    try {
      await put(`/api/shows/${ep.show_id}/speakers`, { episode_id: String(ep.id), speaker_id: ed.id, ...body });
      setEditing(null);
      refetch();
    } catch { showToast({ text: t('common.error.failed') }); }
  };
  // the line being spoken: the last one that has started
  const cur = createMemo(() => {
    if (!timed()) return -1;
    const list = segs(), t = position();
    let lo = 0, hi = list.length - 1, at = -1;
    while (lo <= hi) { const mid = (lo + hi) >> 1; if (list[mid].start <= t) { at = mid; lo = mid + 1; } else hi = mid - 1; }
    return at;
  });
  const q = () => find().trim().toLowerCase();
  const shown = createMemo(() => segs().map((s, i) => ({ s, i })).filter(({ s }) => !q() || s.text.toLowerCase().includes(q()) || (s.speaker ?? '').toLowerCase().includes(q())));

  // Follow playback, except for a few seconds after the listener scrolls or while searching.
  let box!: HTMLDivElement;
  let heldUntil = 0;
  const hold = () => { heldUntil = Date.now() + 5000; };
  const reduce = window.matchMedia('(prefers-reduced-motion: reduce)');
  let first = true;
  // Runs when the line changes (not when the search does).
  createEffect(() => ({ i: cur(), searching: !!q() }), ({ i, searching }, prev) => {
    if ((prev && prev.i === i) || i < 0 || searching || Date.now() < heldUntil) return;
    const el = box?.querySelector<HTMLElement>(`[data-i="${i}"]`);
    if (!el) return;
    el.scrollIntoView({ block: 'center', behavior: first || reduce.matches ? 'auto' : 'smooth' });
    first = false;
  });

  return (
    <div ref={[(el) => { box = el; }, keepScroll((el) => el)]} class="hs" onWheel={hold} onTouchStart={hold} onKeyDown={hold}
      style="position: absolute; top: calc(62px + var(--safe-top)); left: 0; right: 0; bottom: calc(var(--p-ctl) + var(--safe-bottom)); overflow-y: auto; padding: 10px 16px 24px">
      <QuoteBar box={() => box} segs={segs} ep={current} timed={timed} />
      <Show when={data.state === 'ready' || data.state === 'errored' || data.state === 'refreshing'}>
        <Show when={segs().length} fallback={<div class="fx-fade" style="font-size: 15px; color: var(--p-faint); text-align: center; padding: 48px 24px 0">{pending().includes('transcript') ? t('player.pending.transcript') : t('player.transcript.empty')}</div>}>
          <label style="height: 44px; margin-bottom: 18px; border-radius: 22px; background: color-mix(in srgb, var(--p-ink) 12%, transparent); display: flex; align-items: center; gap: 8px; padding: 0 14px; color: var(--p-sub); font-size: 15px">
            <svg style="width: 18px; height: 18px; flex-shrink: 0" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><path d="M17 10.5a6.5 6.5 0 1 1-13 0a6.5 6.5 0 1 1 13 0zM15.5 15.5l5 5"></path></svg>
            <input class="p-find" type="search" placeholder={t('player.transcript.find')} aria-label={t('player.transcript.find')} value={find()} onInput={(e) => setFind(e.currentTarget.value)}
              style="flex: 1; min-width: 0; height: 100%; border: 0; background: none; outline: none; padding: 0; font: inherit; font-size: 15px; color: var(--p-ink)" />
          </label>
          <For each={shown()}>
            {({ s, i }) => {
              const state = () => (!timed() ? 'next' : i === cur() ? 'now' : i < cur() ? 'past' : 'next');
              // The feed's podcast:person by that name: picture and role (a guest is never shown as a host).
              const who = () => personNamed(episodePeople(), s.speaker);
              const body = (
                <>
                  <Show when={s.speaker || timed()}>
                    <div style="display: flex; align-items: center; gap: 8px; margin-bottom: 4px; -webkit-user-select: none; user-select: none">
                      <Show when={s.speaker}>
                        <Show when={who()?.image} fallback={
                          <span aria-hidden="true" style={`width: 22px; height: 22px; border-radius: 11px; font-size: 10px; font-weight: 800; display: flex; align-items: center; justify-content: center; background: ${speakers().get(key(s))}; color: #1B2540`}>{defaultNo(s) ?? initials(s.speaker!)}</span>
                        }>
                          <img src={who()!.image} alt="" loading="lazy" style={`width: 22px; height: 22px; border-radius: 11px; object-fit: cover; flex-shrink: 0; box-shadow: 0 0 0 2px ${speakers().get(key(s))}`} />
                        </Show>
                        <Show when={s.speaker_id} fallback={<span style="font-size: 13px; font-weight: 600; color: var(--p-sub)">{s.speaker}</span>}>
                          <span role="button" tabindex="0" aria-label={t('player.transcript.a11y.rename', { name: s.speaker! })}
                            onClick={(e) => { e.stopPropagation(); setEditing({ i, id: s.speaker_id!, name: defaultNo(s) !== null ? '' : s.speaker! }); }}
                            onKeyDown={(e) => { if (e.key === 'Enter') { e.stopPropagation(); e.preventDefault(); setEditing({ i, id: s.speaker_id!, name: defaultNo(s) !== null ? '' : s.speaker! }); } }}
                            style="font-size: 13px; font-weight: 600; color: var(--p-sub); cursor: pointer; text-decoration: underline dotted; text-underline-offset: 3px">{s.speaker}</span>
                        </Show>
                      </Show>
                      <Show when={byVoice(s.speaker_id)}><span title={t('player.transcript.byVoiceHint')} style="font-size: 12px; color: var(--p-faint)">{t('player.transcript.byVoice')}</span></Show>
                      <Show when={who()}><span style="font-size: 12px; color: var(--p-faint)">{roleName(who()!.role)}</span></Show>
                      <Show when={timed()}><span style="font-size: 12px; color: var(--p-faint); font-variant-numeric: tabular-nums">{clock(s.start)}</span></Show>
                    </div>
                  </Show>
                  <div data-qt style={`font-size: ${state() === 'now' ? '20px' : '17px'}; line-height: 1.45; font-weight: ${state() === 'now' ? 600 : 400}; color: ${state() === 'now' ? 'var(--p-ink)' : state() === 'past' ? 'var(--p-faint)' : 'var(--p-sub)'}`}>{s.text}</div>
                </>
              );
              // Who is talking: a light bar in the speaker's colour.
              const shade = () => (key(s) ? `border-left: 3px solid ${speakers().get(key(s))}; padding-left: 10px;` : '');
              // New line: fade and slide in; a speaker just named: fade its bar in.
              const had = prevKeys.get(i);
              const fx = arrive(i) ?? (had !== undefined && !had && key(s) ? 'fx-shade' : undefined);
              prevKeys.set(i, key(s));
              const editor = (
                <Show when={editing()?.i === i}>
                  <div onClick={(e) => e.stopPropagation()} style="margin: 0 8px 20px; padding: 12px; border-radius: 16px; background: color-mix(in srgb, var(--p-ink) 10%, transparent)">
                    <input class="p-find" aria-label={t('player.transcript.a11y.speakerName')} placeholder={t('player.transcript.nameFor', { name: s.speaker ?? '' })} value={editing()!.name} autofocus
                      onInput={(e) => setEditing({ ...editing()!, name: e.currentTarget.value })}
                      onKeyDown={(e) => { if (e.key === 'Enter') saveSpeaker({ name: editing()!.name }); if (e.key === 'Escape') setEditing(null); }}
                      style="width: 100%; height: 40px; border-radius: 12px; border: 0; padding: 0 12px; font: inherit; font-size: 15px; background: color-mix(in srgb, var(--p-ink) 12%, transparent); color: var(--p-ink); outline: none" />
                    <Show when={byVoice(editing()!.id)}>
                      <div style="font-size: 12px; color: var(--p-faint); margin: 8px 2px 0; line-height: 1.4">
                        {around((link) => t('player.transcript.voiceNote', { link }))[0]}
                        <button onClick={forgetVoice} style="border: 0; padding: 0; background: none; font: inherit; color: var(--p-sub); text-decoration: underline; cursor: pointer">{t('player.transcript.forgetVoice')}</button>{around((link) => t('player.transcript.voiceNote', { link }))[1]}
                      </div>
                    </Show>
                    <Show when={others().length}>
                      <div style="font-size: 12px; color: var(--p-faint); margin: 10px 2px 6px">{t('player.transcript.samePerson')}</div>
                      <div style="display: flex; flex-wrap: wrap; gap: 6px">
                        <For each={others()}>{(o) => (
                          <button onClick={() => saveSpeaker({ merge_into: o.id })}
                            style={`height: 30px; padding: 0 12px; border-radius: 15px; border: 0; font: inherit; font-size: 13px; font-weight: 600; cursor: pointer; background: ${speakers().get(o.id) ?? '#AEB9FF'}; color: #1B2540`}>{o.name}</button>
                        )}</For>
                      </div>
                    </Show>
                    <div style="display: flex; justify-content: flex-end; gap: 8px; margin-top: 12px">
                      <button onClick={() => setEditing(null)} style="height: 34px; padding: 0 14px; border-radius: 17px; border: 0; background: none; color: var(--p-sub); font: inherit; font-size: 14px; cursor: pointer">{t('common.cancel')}</button>
                      <button onClick={() => saveSpeaker({ name: editing()!.name })} style="height: 34px; padding: 0 16px; border-radius: 17px; border: 0; background: var(--p-ink); color: var(--p-bg, #111); font: inherit; font-size: 14px; font-weight: 600; cursor: pointer">{t('common.save')}</button>
                    </div>
                  </div>
                </Show>
              );
              return (
                <>
                  {timed()
                    // Not a <button>: its text must be selectable, to share a quote (QuoteBar). A tap that ends a selection does not seek.
                    ? <div role="button" tabindex="0" data-i={i} data-anchor class={fx} aria-current={state() === 'now' ? 'true' : undefined}
                        onClick={() => { const sel = window.getSelection(); if (sel && !sel.isCollapsed) return; heldUntil = 0; seekTo(s.start); }}
                        onKeyDown={(e) => { if (e.target !== e.currentTarget || (e.key !== 'Enter' && e.key !== ' ')) return; e.preventDefault(); heldUntil = 0; seekTo(s.start); }}
                        style={`display: block; width: calc(100% - 16px); margin: 0 8px 20px; padding: 0; border: 0; background: none; color: inherit; font: inherit; text-align: left; cursor: pointer; ${shade()}`}>{body}</div>
                    : <div data-i={i} data-anchor class={fx} style={`margin: 0 8px 20px; ${shade()}`}>{body}</div>}
                  {editor}
                </>
              );
            }}
          </For>
        </Show>
      </Show>
    </div>
  );
}
