// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createSignal, onSettled } from 'solid-js';
import { get, type Episode } from '../../api';
import { metaLine } from '../../format';
import { link } from '../../router';
import { Sheet } from './Sheet';
import { art } from './details';
import { t, type PlainKey } from '../../i18n';

export interface Person { name: string; role?: string; group?: string; image?: string; url?: string }

// Avatar colours from the artboard, then three more in the same key.
const PASTELS: [string, string][] = [['#AEB9FF', '#1B2540'], ['#F2B37A', '#3A1E06'], ['#B9DCC6', '#123322'], ['#E6BDE9', '#3A1240'], ['#F0D58A', '#3A2E06'], ['#A9D8E0', '#0D3238']];
export const pastel = (i: number) => PASTELS[((i % PASTELS.length) + PASTELS.length) % PASTELS.length];

export function initials(name: string): string {
  const words = name.replace(/[^\p{L}\p{N}\s]/gu, ' ').split(/\s+/).filter(Boolean);
  if (!words.length) return '?';
  // Whole characters, not UTF-16 halves (letters outside the BMP).
  const first = (w: string) => Array.from(w)[0] ?? '';
  return (first(words[0]) + (words.length > 1 ? first(words[words.length - 1]) : '')).toUpperCase();
}
export const hash = (s: string) => { let h = 0; for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0; return h; };
// The podcast-namespace roles are a closed list (podcastindex taxonomy): the common ones have
// their own words; any other role is the feed's own, capitalized.
const ROLES: Record<string, PlainKey> = {
  host: 'episode.role.host', cohost: 'episode.role.cohost', guest: 'episode.role.guest', 'guest host': 'episode.role.guestHost',
  producer: 'episode.role.producer', editor: 'episode.role.editor', 'executive producer': 'episode.role.executiveProducer', composer: 'episode.role.composer',
  announcer: 'episode.role.announcer', narrator: 'episode.role.narrator', reporter: 'episode.role.reporter', writer: 'episode.role.writer',
};
export const roleName = (r?: string) => {
  const s = (r || 'host').trim();
  const k = ROLES[s.toLowerCase()];
  return k ? t(k) : s.charAt(0).toUpperCase() + s.slice(1);
};

/** Only pictures served by Phon itself are shown; anything else falls back to initials. */
export const localImage = (url?: string) => (url && url.startsWith('/') && !url.startsWith('//') ? url : '');

export function Avatar(p: { name: string; image?: string; size: number; font: number; bg: string; fg: string }) {
  const [broken, setBroken] = createSignal(false);
  const box = () => `width: ${p.size}px; height: ${p.size}px; border-radius: ${p.size / 2}px; flex-shrink: 0;`;
  return (
    <Show when={localImage(p.image) && !broken()} fallback={
      <span style={`${box()} margin: 0 auto; display: flex; align-items: center; justify-content: center; font-size: ${p.font}px; font-weight: 700; background: ${p.bg}; color: ${p.fg}`}>{initials(p.name)}</span>
    }>
      <img src={localImage(p.image)} alt="" loading="lazy" onError={() => setBroken(true)} style={`${box()} margin: 0 auto; display: block; object-fit: cover; background: ${p.bg}`} />
    </Show>
  );
}

/** A person's episodes across the shows the user follows. */
export function PersonSheet(p: { person: Person; index: number; here: Episode; onClose: () => void }) {
  const [list, setList] = createSignal<Episode[] | null>(null);
  onSettled(() => {
    get<Episode[]>('/api/people?name=' + encodeURIComponent(p.person.name)).then((l) => setList(l.length ? l : [p.here]), () => setList([p.here]));
  });
  const c = pastel(p.index);
  return (
    <Sheet label={p.person.name} onClose={p.onClose}>
      <div style="display: flex; align-items: center; gap: 14px; padding: 0 4px">
        <div style="flex-shrink: 0; display: flex"><Avatar name={p.person.name} image={p.person.image} size={64} font={20} bg={c[0]} fg={c[1]} /></div>
        <div style="min-width: 0">
          <div class="serif" style="font-size: 24px; line-height: 1.2; letter-spacing: -0.2px">{p.person.name}</div>
          <div style="font-size: 13px; color: var(--sub); margin-top: 2px">{roleName(p.person.role)}</div>
        </div>
      </div>
      <Show when={list()}>
        {(l) => (
          <>
            <div class="ep-lbl" style="display: flex; justify-content: space-between; margin-top: 22px"><span>{t('episode.person.episodes')}</span><span style="font-weight: 600; letter-spacing: 0; text-transform: none; color: var(--faint)">{l().length}</span></div>
            <div style="background: var(--card); border-radius: 22px; padding: 4px 16px">
              <For each={l()}>
                {(e, i) => (
                  <a {...link('/episode/' + e.id)} aria-current={e.id === p.here.id ? 'page' : undefined}
                    style={`display: flex; gap: 12px; align-items: center; padding: 12px 0; border-top: ${i() ? '1px solid var(--line)' : '0'}; text-decoration: none; color: var(--ink)`}>
                    <img src={art('episode', e.id, 96)} alt="" loading="lazy" style="width: 48px; height: 48px; border-radius: 12px; object-fit: cover; flex-shrink: 0; background: var(--soft)" />
                    <div style="flex: 1; min-width: 0">
                      <div class="ellipsis" style="font-size: 13px; color: var(--sub)">{e.show_title}</div>
                      <div class="clamp2" style="font-size: 15px; font-weight: 600; line-height: 1.25; margin-top: 1px">{e.title}</div>
                      <div style="font-size: 13px; color: var(--faint); margin-top: 2px">{metaLine(e.published_at, e.duration)}</div>
                    </div>
                  </a>
                )}
              </For>
            </div>
          </>
        )}
      </Show>
    </Sheet>
  );
}
