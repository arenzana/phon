// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { workerLine } from './ai';

describe('workerLine', () => {
  it('names each state, offline as a wait rather than an error', () => {
    expect(workerLine({ name: 'parakeet', status: 'online' })).toBe('Online');
    expect(workerLine({ name: 'parakeet', status: 'busy' })).toBe('Busy · transcribing');
    expect(workerLine({ name: 'voz', status: 'off' })).toBe('Off');
    expect(workerLine({ name: 'voz', status: 'offline' })).toBe('Offline · transcripts wait');
    expect(workerLine({ name: 'voz', status: 'offline', since: Date.UTC(2026, 11, 21, 10, 0) })).toMatch(/^Offline since .+ · transcripts wait$/);
  });
});
