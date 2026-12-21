// SPDX-License-Identifier: AGPL-3.0-or-later
// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { match } from './router';

describe('match', () => {
  it('decodes params and does not throw on a malformed URL', () => {
    expect(match('/episode/:id', '/episode/a%20b')).toEqual({ id: 'a b' });
    expect(match('/episode/:id', '/episode/%E0')).toBeNull();
  });
});
