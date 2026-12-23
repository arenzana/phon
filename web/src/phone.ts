// SPDX-License-Identifier: AGPL-3.0-or-later
// When the full player uses its thumb-reach (phone) layout. As the native app
// (layout 3.2): phones, and iPad at every width, portrait and landscape; the Mac
// keeps the wider layout. The web can't tell an iPad from a Mac by width, so:
// under 600 px wide, or a touch screen without hover (phones, iPad and Android
// tablets; not a desktop or laptop with a mouse or trackpad, even with touch).
// Above 600 px the player's body is a centred 592 px column (Player). A .ts
// file on purpose: the px-to-rem build step only rewrites .tsx and .css, and a
// media query must stay in px.
import { createSignal } from 'solid-js';

export const PHONE_QUERY = '(max-width: 599.98px), (pointer: coarse) and (hover: none)';

const mq = typeof matchMedia === 'function' ? matchMedia(PHONE_QUERY) : null;
const [phone, setPhone] = createSignal(!!mq?.matches);
mq?.addEventListener?.('change', (e) => setPhone(e.matches));

/** True when the player uses the phone layout (phones and touch tablets); false on desktops. */
export const phoneWidth = phone;

// The player's body column: the window up to 592 px (native's iPad column).
export const COLUMN = 592;
const [w, setW] = createSignal(typeof innerWidth === 'number' ? innerWidth : 390);
if (typeof addEventListener === 'function') addEventListener('resize', () => setW(innerWidth));
/** Width of the player's body column in CSS px. */
export const columnWidth = () => Math.min(w(), COLUMN);
