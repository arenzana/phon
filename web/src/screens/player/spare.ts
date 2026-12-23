// SPDX-License-Identifier: AGPL-3.0-or-later
// How the phone player shares its spare height between the space above the
// artwork, the artwork-to-title gap and the gap under the title (above the
// controls). Same rule and numbers as the native app (SpareSplit, layout 3.3).
//
// spare = the height left after the artwork and the title row, counting the
// artwork-to-title gap. The artwork sits 38 under the top bar and the title 18
// under the artwork; everything else goes between the title and the controls.
// When there is less room the top gives way first, down to 18, keeping 12
// under the title. Only when the screen is too tight for 18 + 18 + 12 do the
// top and bottom shrink, in proportion 18:12, while the artwork-to-title gap
// stays 18. (The artwork's size is worked out with a top of 18, so the lower
// anchor never makes it smaller.)

export type Split = { above: number; gap: number; below: number };

export const GAP = 18;        // artwork to title, fixed
export const TOP = 38;        // top bar to artwork, when there is room
export const TOP_MIN = 18;    // top bar to artwork, at least (before the tight case)
export const BOTTOM_MIN = 12; // title to controls, at least

export function spareSplit(spare: number): Split {
  if (spare <= TOP_MIN + GAP + BOTTOM_MIN) {
    const free = Math.max(0, spare - GAP);
    const above = (free * TOP_MIN) / (TOP_MIN + BOTTOM_MIN);
    return { above, gap: GAP, below: free - above };
  }
  const above = Math.min(TOP, spare - GAP - BOTTOM_MIN);
  return { above, gap: GAP, below: spare - above - GAP };
}
