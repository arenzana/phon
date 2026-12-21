// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show } from 'solid-js';
import { createRequest } from '../../request';
import { del, get, type Voice } from '../../api';
import { Group, Page, SubHeader, failed } from './parts';

// Settings › Speakers › Voices: the voices your names taught Phon, by show
// (voice matching, api.md "Voice matching"). Forgetting one stops naming
// speakers by it; the names you gave stay.
export function Voices() {
  const [voices, { mutate }] = createRequest(() => get<{ voices: Voice[] }>('/api/voices').then((r) => r.voices));
  const shows = () => {
    const by = new Map<number, { title: string; voices: Voice[] }>();
    for (const v of voices() ?? []) {
      if (!by.has(v.show_id)) by.set(v.show_id, { title: v.show_title, voices: [] });
      by.get(v.show_id)!.voices.push(v);
    }
    return [...by.values()];
  };
  const forget = async (v: Voice) => {
    try {
      await del(`/api/voices/${v.id}`);
      mutate((xs) => (xs ?? []).filter((x) => x.id !== v.id));
    } catch (e) { failed(e); }
  };
  return (
    <Page>
      <SubHeader title="Voices" />
      <div style="font-size: 14px; color: var(--sub); line-height: 1.45; margin: 0 4px 16px">
        When you name a speaker in a transcript, Phon learns their voice on that show and names them in its other episodes ("by voice"). Voices are kept on this server, for you only. Forget one to stop it; the names you gave stay.
      </div>
      <Show when={voices.latest !== undefined}>
        <For each={shows()} fallback={<div class="box"><div class="row" style="color: var(--faint)">None yet. Name a speaker in a transcript to start.</div></div>}>
          {(sh) => (
            <>
              <Group>{sh.title}</Group>
              <div class="box">
                <For each={sh.voices}>
                  {(v) => (
                    <div class="row">
                      <div style="flex: 1; min-width: 0">
                        <div class="ellipsis">{v.name}</div>
                        <div style="font-size: 13px; color: var(--sub); margin-top: 2px">
                          {v.ready ? `From ${v.episodes} episode${v.episodes === 1 ? '' : 's'}` : 'Learning: the episode needs speaker labels'}
                        </div>
                      </div>
                      <button aria-label={'Forget the voice of ' + v.name} onClick={() => forget(v)}
                        style="border: 0; background: none; font: inherit; color: var(--accent-text); font-weight: 600; cursor: pointer">Forget</button>
                    </div>
                  )}
                </For>
              </div>
            </>
          )}
        </For>
      </Show>
    </Page>
  );
}
