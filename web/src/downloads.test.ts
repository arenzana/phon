// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { playable, type Download } from './downloads';

const original = { state: 'original' } as any, ready = { state: 'ready', rendition: { key: 'r1' } } as any;
const base: Download = { episode_id: 1, show_id: 1, url: '/api/episodes/1/audio?v=original', bytes: 10, state: 'done', at: 1, status: original };

describe('playable', () => {
  it('a finished download plays from its status', () => {
    expect(playable(base)).toBe(original);
  });
  it('while an upgrade is on its way, the copy it replaces still plays', () => {
    expect(playable({ ...base, state: 'downloading', status: ready, url: '/api/episodes/1/audio?v=r1', replaces: base.url, replaces_status: original })).toBe(original);
  });
  it('nothing stored yet: nothing to play offline', () => {
    expect(playable({ ...base, state: 'queued', status: undefined })).toBeNull();
    expect(playable(undefined)).toBeNull();
  });
});
