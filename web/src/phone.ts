// SPDX-License-Identifier: AGPL-3.0-or-later
// The full player's layout. Since 0.1.7 it uses the thumb-reach layout (as the
// native app, layout 3.3) at every width and with any pointer: Isma's desktop
// window of about 615 px with a mouse still got the old desktop layout (show
// name and title under the artwork, timeline above the controls) under the
// 0.1.6 rule (under 600 px, or touch without hover). Wider than 592 px, the
// player's body is a centred 592 px column (Player). A .ts file on purpose:
// the px-to-rem build step only rewrites .tsx and .css.
import { createSignal } from 'solid-js';

/** True when the player uses the thumb-reach layout: always, since 0.1.7.
 * Kept as a function so the few places that branch on it stay readable. */
export const phoneWidth = () => true;

// The player's body column: the window up to 592 px (native's iPad column).
export const COLUMN = 592;
const [w, setW] = createSignal(typeof innerWidth === 'number' ? innerWidth : 390);
if (typeof addEventListener === 'function') addEventListener('resize', () => setW(innerWidth));
/** Width of the player's body column in CSS px. */
export const columnWidth = () => Math.min(w(), COLUMN);
