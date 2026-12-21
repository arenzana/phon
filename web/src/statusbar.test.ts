// @vitest-environment happy-dom
import { describe, it, expect } from 'vitest';
import { setBaseColor, setTopColor, statusColor } from './statusbar';

describe('status bar colour', () => {
  it('follows the theme, the open player, and back', () => {
    setBaseColor('#F4EFE7');
    expect(statusColor()).toBe('#F4EFE7');
    setTopColor('#3A3A3C');                       // player opens
    expect(statusColor()).toBe('#3A3A3C');
    expect(document.querySelector('meta[name="theme-color"]')?.getAttribute('content')).toBe('#3A3A3C');
    expect(document.documentElement.style.backgroundColor).not.toBe('');
    setBaseColor('#16181C');                      // theme changes under the open player: the tint stays
    expect(statusColor()).toBe('#3A3A3C');
    setTopColor('#22314A');                       // another episode
    expect(statusColor()).toBe('#22314A');
    setTopColor(null);                            // player closes: the new theme
    expect(statusColor()).toBe('#16181C');
  });
});
