// SPDX-License-Identifier: AGPL-3.0-or-later
// Artwork comes from the server's resized cache, never straight from the
// publisher: smaller files, and the listener's address stays private.
// Ask for about twice the displayed size (retina).
export const episodeArt = (id: number, px: number) => `/api/art/episode/${id}?s=${Math.round(px * 2)}`;
export const showArt = (id: number, px: number) => `/api/art/show/${id}?s=${Math.round(px * 2)}`;
export const chapterArt = (id: number, px: number) => `/api/art/chapter/${id}?s=${Math.round(px * 2)}`;
