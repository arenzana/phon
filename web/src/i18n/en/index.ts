// SPDX-License-Identifier: AGPL-3.0-or-later
// The English catalog: the source of truth for every other locale. One file
// per screen area; keys are namespaced by that area (`player.chapters.next`).
// Strings that are only spoken by screen readers carry an `a11y` segment.
import common from './common';
import app from './app';
import nav from './nav';
import inbox from './inbox';
import queue from './queue';
import library from './library';
import search from './search';
import downloads from './downloads';
import player from './player';
import episode from './episode';
import show from './show';
import menu from './menu';
import settings from './settings';
import signin from './signin';
import share from './share';
import cellular from './cellular';
import admin from '../admin/en';

/** Each namespace file by its prefix, for the catalog tests. */
export const parts = { common, app, nav, inbox, queue, library, search, downloads, player, episode, show, menu, settings, signin, share, cellular, admin } as const;

export default {
  ...common, ...app, ...nav, ...inbox, ...queue, ...library, ...search, ...downloads,
  ...player, ...episode, ...show, ...menu, ...settings, ...signin, ...share, ...cellular, ...admin,
} as const;
