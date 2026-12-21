// SPDX-License-Identifier: AGPL-3.0-or-later
// The playing episode's waveform: the analysis "peaks" (docs/api.md), fetched
// when the episode changes and again when its analysis lands. [] until then.
// The "analysis" event can be missed (an installed iPhone app in the
// background drops its event stream), so while the waveform is still empty
// it is asked for again when the app comes back and every 30 s for 10 min.
import { createEffect, createRoot, createSignal } from 'solid-js';
import { get } from './api';
import { onEpisodeEvent } from './audioevents';
import { current } from './player';

const cache = new Map<number, number[]>();
const [peaks, setPeaks] = createSignal<number[]>([]);
export { peaks };

async function load(id: number) {
  const known = cache.get(id);
  if (known?.length) { setPeaks(known); return; }
  setPeaks([]);
  try {
    const a = await get<{ peaks?: number[] }>(`/api/episodes/${id}/analysis?for=player`);
    const p = Array.isArray(a.peaks) ? a.peaks : [];
    if (p.length) cache.set(id, p);
    if (current()?.id === id) setPeaks(p);
  } catch { /* not analysed yet (404) or offline: drawn when it lands */ }
}

createRoot(() => {
  createEffect(() => current()?.id, (id) => { if (id) void load(id); else setPeaks([]); });
});
let since = 0, tries = 0;
function retry() {
  const id = current()?.id;
  if (!id || peaks().length || document.hidden) return;
  void load(id);
}
createRoot(() => createEffect(() => current()?.id, () => { since = Date.now(); tries = 0; }));
setInterval(() => { if (!peaks().length && Date.now() - since < 10 * 60_000 && tries++ < 20) retry(); }, 30_000);
document.addEventListener('visibilitychange', () => { if (!document.hidden) retry(); });
onEpisodeEvent((e) => { if (e.what === 'analysis' && e.episode_id === current()?.id) { cache.delete(e.episode_id); void load(e.episode_id); } });
