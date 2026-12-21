// SPDX-License-Identifier: AGPL-3.0-or-later
// The playing episode's podcast:person list (the episode's own, else the
// show's), for speaker avatars in the transcript and chapters.
import { createRoot } from 'solid-js';
import { createRequest } from './request';
import { get, type Episode, type Show } from './api';
import { current } from './player';
import { persons } from './screens/episode/details';
import type { Person } from './screens/episode/people';

const [people] = createRoot(() => createRequest(() => current()?.id, async (id): Promise<Person[]> => {
  const ep = await get<Episode>(`/api/episodes/${id}`).catch(() => null);
  if (!ep) return [];
  let list = persons(ep, undefined);
  if (!list.length) {
    const show = await get<Show>(`/api/shows/${ep.show_id}`).catch(() => undefined);
    list = persons(ep, show);
  }
  return list;
}));

export const episodePeople = () => people.latest ?? [];

/** People whose full name a chapter title mentions ("Interview with Jeb Brooks"). */
export function peopleIn(title: string): Person[] {
  const t = ' ' + title.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, ' ') + ' ';
  return episodePeople().filter((p) => {
    const n = p.name.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, ' ').trim();
    return n.includes(' ') && t.includes(' ' + n + ' ');
  });
}
