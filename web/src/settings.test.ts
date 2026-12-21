// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it, vi } from 'vitest';

const sent: any[] = [];
vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  patch: vi.fn(async (_path: string, body: any) => { sent.push(body); return { id: 1, name: 'u', settings: { speed: 2 } }; }),
  get: vi.fn(async () => ({ id: 1, name: 'u', settings: {} })),
}));

import { mergeLocal, patchSettings, setMe, me } from './state';

describe('settings merge', () => {
  it('merges nested keys locally and removes null ones', () => {
    expect(mergeLocal({ a: 1, audio: { bleep: 'mute', trim: true } }, { audio: { trim: null, mono: true }, b: 2 }))
      .toEqual({ a: 1, b: 2, audio: { bleep: 'mute', mono: true } });
  });

  it('sends only the change, with its time; undefined becomes null', async () => {
    setMe({ id: 1, name: 'u', settings: { speed: 1, skip_back: 15 } } as any);
    const before = Date.now();
    await patchSettings({ speed: 2, audio: { bleep: undefined } });
    expect(sent[0].settings_patch).toEqual({ speed: 2, audio: { bleep: null } });
    expect(sent[0].settings_at).toBeGreaterThanOrEqual(before);
    expect(sent[0].settings).toBeUndefined();
    expect(me()?.settings).toEqual({ speed: 2 }); // the server's merged copy
  });
});
