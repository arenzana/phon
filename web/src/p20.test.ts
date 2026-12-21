// @vitest-environment happy-dom
import { describe, expect, test } from 'vitest';
import { contentLinks, funding, personNamed, persons, trailers } from './screens/episode/details';
import { bitesOf } from './clipshare';

const ep: any = { id: 7, show_id: 3, duration: 600, meta: {
  funding: [{ url: 'https://patreon.com/x', text: 'Patreon' }, { url: 'javascript:alert(1)' }],
  content_links: [{ url: 'https://www.youtube.com/watch?v=1' }, { url: 'https://example.com/post', text: '' }],
  persons: [{ name: 'Ann Host', role: 'host', image: 'https://img/a.jpg' }, { name: 'Jeb Brooks', role: 'guest' }],
} };
const show: any = { id: 3, meta: { funding: [{ url: 'https://patreon.com/x' }, { url: 'https://ko-fi.com/y' }], trailers: [{ title: 'Season 2', url: 'https://t/a.mp3' }, { title: 'bad' }] } };

describe('Podcasting 2.0 on the web', () => {
  test('funding: episode then show, once each, http only', () => {
    expect(funding(ep, show)).toEqual([{ url: 'https://patreon.com/x', text: 'Patreon' }, { url: 'https://ko-fi.com/y', text: 'ko-fi.com' }]);
  });
  test('content links get labels', () => {
    expect(contentLinks(ep.meta).map((l) => l.text)).toEqual(['Watch on YouTube', 'Read the article']);
  });
  test('persons: pictures through Phon, roles kept', () => {
    const ps = persons(ep, show);
    expect(ps[0].image).toBe('/api/art/episode/7/person/0?s=256');
    expect(ps[1].image).toBeUndefined();
    expect(personNamed(ps, ' jeb  brooks')?.role).toBe('guest');
  });
  test('a first-name speaker label matches the one person with that first name', () => {
    const ps: any[] = [{ name: 'Kevin Finn', role: 'host' }, { name: 'Sam Lee', role: 'guest' }, { name: 'Sam Ortiz' }];
    expect(personNamed(ps, 'Kevin')?.name).toBe('Kevin Finn');
    expect(personNamed(ps, 'KEVIN ')?.role).toBe('host');
    expect(personNamed(ps, 'Sam')).toBeUndefined();        // two Sams: no guess
    expect(personNamed(ps, 'Kevin Smith')).toBeUndefined(); // a full name must match fully
    expect(personNamed(ps, 'Lee')).toBeUndefined();         // last names are not first names
  });
  test('trailers with audio only', () => {
    expect(trailers(show)).toEqual([{ n: 0, title: 'Season 2' }]);
  });
  test('soundbites become 5–90 s clips inside the episode', () => {
    expect(bitesOf([{ start: 100, duration: 20, title: 'Best bit' }, { start: 590, duration: 30 }, { start: 200, duration: 300 }, { start: 700, duration: 10 }], 600))
      .toEqual([{ start: 100, end: 120, title: 'Best bit' }, { start: 590, end: 600, title: '' }, { start: 200, end: 290, title: '' }]);
  });
});
