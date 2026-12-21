// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createSignal, onCleanup } from 'solid-js';
import type { Episode } from '../api';
import { platform } from '../platform';
import { downloadInfo } from './DownloadGlyph';
import { showToast, queue, inbox, setState, triage, moveAfter } from '../state';
import { shareEpisode } from '../share';
import { clock } from '../format';
import { current, playing, position, toggleCurrent, load, leaveQueue, closePlayer } from '../player';
import { openClip } from '../clipshare';
import { navigate, route } from '../router';

// The episode long-press menu (hold a card or the player's artwork on touch,
// right-click with a mouse): native's menu (EpisodeMenu.swift), the same
// everywhere: play, queue, downloads, pages, and for the playing episode stop.
// design notes: "Pause and cancel live in Library › Downloads and the episode's long-press menu."

// The menu's actions are taken when it opens (as before: it does not change while open).
const [open, setOpen] = createSignal<{ ep: Episode; x: number; y: number; groups: Item[][] } | null>(null);
const openAt = (ep: Episode, x: number, y: number) => setOpen({ ep, x, y, groups: items(ep) });

/** Attach to an episode card: a 500 ms hold without moving, or a right-click, opens the menu. */
export function longPress(el: HTMLElement, ep: () => Episode) {
  let t: number | undefined, x0 = 0, y0 = 0, fired = false;
  const cancel = () => { clearTimeout(t); t = undefined; };
  el.style.setProperty('-webkit-touch-callout', 'none'); // no iOS image callout under the hold
  el.addEventListener('pointerdown', (e) => {
    if (e.pointerType === 'mouse' || (e.target as HTMLElement).closest('[aria-label="Reorder"]')) return;
    fired = false; x0 = e.clientX; y0 = e.clientY; cancel();
    t = window.setTimeout(() => { fired = true; navigator.vibrate?.(10); openAt(ep(), x0, y0); }, 500);
  });
  el.addEventListener('pointermove', (e) => { if (t && Math.hypot(e.clientX - x0, e.clientY - y0) > 8) cancel(); });
  el.addEventListener('pointerup', cancel);
  el.addEventListener('pointercancel', cancel);
  el.addEventListener('contextmenu', (e) => { e.preventDefault(); cancel(); openAt(ep(), e.clientX, e.clientY); });
  // the hold must not also count as a tap on what is under the finger
  el.addEventListener('click', (e) => { if (fired) { e.preventDefault(); e.stopPropagation(); fired = false; } }, true);
}

interface Item { label: string; run: () => unknown; danger?: boolean; accent?: boolean }

/** Download actions for the episode (unchanged from before). */
function downloadItems(ep: Episode): Item[] {
  if (!ep.has_audio) return [];
  const d = downloadInfo(ep.id), id = ep.id, dl = platform.downloads;
  switch (d?.state) {
    case undefined: return [{ label: 'Download', run: () => dl.start(ep) }];
    case 'downloading': return [{ label: 'Pause download', run: () => dl.pause(id) }, { label: 'Cancel download', run: () => dl.remove(id) }];
    case 'paused': return [{ label: 'Resume download', run: () => dl.resume(id) }, { label: 'Cancel download', run: () => dl.remove(id) }];
    case 'failed': return [{ label: 'Retry download', run: () => dl.resume(id) }, { label: 'Cancel download', run: () => dl.remove(id) }];
    case 'done': return [{ label: 'Remove download', run: () => dl.remove(id).then(() => showToast({ text: 'Download removed', undo: () => void dl.start(ep) })) }];
    default: return [{ label: 'Cancel download', run: () => dl.remove(id) }]; // queued, preparing
  }
}

/** Opening a page from the menu: over the player, it replaces it (closes it). */
const go = (to: string) => navigate(to, { replace: route().startsWith('/player') });

/** The one long-press menu for an episode, as native EpisodeMenuItems: sections of
 *  actions; the playing episode also gets the player's. */
export function items(ep: Episode): Item[][] {
  const cur = current()?.id === ep.id;
  const inQueue = queue().some((e) => e.id === ep.id), inInbox = inbox().some((e) => e.id === ep.id);
  const play: Item[] = cur ? [{ label: playing() ? 'Pause' : 'Play', run: toggleCurrent }]
    : ep.has_audio ? [{ label: 'Play', run: () => load(ep) }] : [];
  const leave = (state: 'played' | 'none', text: string) => {
    const all = queue(), at = all.findIndex((x) => x.id === ep.id), after = at > 0 ? all[at - 1].id : 0;
    return setState(ep, state).then(() => showToast({ text, undo: () => setState(ep, 'queued').then(() => moveAfter(ep.id, after), () => {}) }), () => {});
  };
  const queueItems: Item[] = cur ? [{ label: 'Remove from Queue', run: () => leaveQueue('none') }]
    : inQueue ? [{ label: 'Remove from Queue', run: () => leave('none', 'Removed from Queue') }]
    : inInbox ? [{ label: 'Add to Queue', run: () => triage.queue(ep) }, { label: 'Hold', run: () => triage.hold(ep) }, { label: 'Dismiss', run: () => triage.unable(ep) }]
    : ep.has_audio ? [{ label: 'Add to Queue', run: () => setState(ep, 'queued').then(() => showToast({ text: 'Added to Queue' }), () => {}) }] : [];
  if (ep.state !== 'played') queueItems.push({ label: 'Mark as played', run: () => cur ? leaveQueue('played') : inQueue ? leave('played', 'Marked as played') : setState(ep, 'played').then(() => showToast({ text: 'Marked as played' }), () => {}) });
  const pages: Item[] = [
    { label: 'Episode info', run: () => go('/episode/' + ep.id) },
    { label: 'Go to show', run: () => go('/library/' + ep.show_id) },
  ];
  // Share: the card preview (design canvas ShareFlowPhone, row). "Share from"
  // only with a position in the episode; the playing episode also shares a clip (ClipSheet.dc.html, menu).
  const at = cur ? position() : ep.position ?? 0;
  const shares: Item[] = [{ label: 'Share episode…', run: () => shareEpisode(ep, at), accent: true }];
  if (at >= 1) shares.push({ label: `Share from ${clock(at)}`, run: () => shareEpisode(ep, at, true), accent: true });
  if (cur && ep.has_audio) shares.push({ label: 'Share a clip…', run: () => openClip(at) });
  const stop: Item[] = cur ? [{ label: 'Stop playing', run: closePlayer, danger: true }] : [];
  return [play, queueItems, downloadItems(ep), pages, shares, stop].filter((g) => g.length);
}

/** Rendered once by App. */
export function EpisodeMenuHost() {
  const close = () => setOpen(null);
  const key = (e: KeyboardEvent) => { if (e.key === 'Escape') close(); };
  document.addEventListener('keydown', key);
  onCleanup(() => document.removeEventListener('keydown', key));
  return (
    <Show when={open()} keyed>
      {(o) => {
        const groups = o.groups, n = groups.reduce((k, g) => k + g.length, 0);
        const left = Math.max(12, Math.min(o.x - 110, innerWidth - 232));
        const top = Math.max(12, Math.min(o.y + 8, innerHeight - 24 - 46 * Math.max(1, n) - 9 * groups.length - 40));
        return (
          <div style="position: fixed; inset: 0; z-index: 60" onPointerDown={(e) => { if (e.target === e.currentTarget) close(); }} onContextMenu={(e) => { e.preventDefault(); close(); }}>
            <div role="menu" aria-label={o.ep.title} style={`position: absolute; left: ${left}px; top: ${top}px; width: 220px; padding: 6px; border-radius: 18px; background: var(--card); box-shadow: 0 14px 40px rgba(23,21,26,0.22); display: flex; flex-direction: column; gap: 2px`}>
              <div class="ellipsis" style="font-size: 12px; color: var(--sub); padding: 6px 10px 4px">{o.ep.title}</div>
              <Show when={n} fallback={<div style="font-size: 14px; color: var(--sub); padding: 10px">No actions</div>}>
                <For each={groups}>
                  {(g, gi) => (
                    <>
                      <Show when={gi()}><div role="separator" style="height: 1px; background: var(--line); margin: 4px 8px" /></Show>
                      <For each={g}>
                        {(it) => <button role="menuitem" class="dl-menu" style={`text-align: left; height: 44px; background: none${it.danger ? '; color: #C0392B' : it.accent ? '; color: var(--accent-text); font-weight: 600' : ''}`} onClick={() => { close(); void it.run(); }}>{it.label}</button>}
                      </For>
                    </>
                  )}
                </For>
              </Show>
            </div>
          </div>
        );
      }}
    </Show>
  );
}
