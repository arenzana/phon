// @vitest-environment happy-dom
import { expect, test } from 'vitest';
import { bundleIn, dialogsAllowReload } from './update';
import { previewHref, showHref } from './ui/ShowTiles';

test('the bundle a fresh index.html would run', () => {
  expect(bundleIn('<script type="module" crossorigin src="/assets/index-CiwpWHXF.js"></script>')).toBe('/assets/index-CiwpWHXF.js');
  expect(bundleIn('<script src="/assets/a.js" type="module"></script>')).toBe('/assets/a.js');
  expect(bundleIn('<html></html>')).toBe('');
});

test('show tiles open the show page, else a preview', () => {
  expect(showHref({ show_id: 4, title: 'A', feed_url: 'https://a/f' } as any)).toBe('/library/4');
  expect(showHref({ title: 'B', feed_url: 'https://b/f?x=1' } as any)).toBe(previewHref('https://b/f?x=1'));
  expect(previewHref('https://b/f?x=1')).toBe('/show?feed=https%3A%2F%2Fb%2Ff%3Fx%3D1');
  expect(showHref({ title: 'C D' } as any)).toBe('/search?q=C%20D');
});

test('the full player does not hold an update back; other dialogs do', () => {
  document.body.innerHTML = '<div role="dialog" data-reloadable aria-label="Now playing"></div>';
  expect(dialogsAllowReload()).toBe(true);
  document.body.innerHTML += '<div role="dialog" aria-label="Download now over cellular?"></div>';
  expect(dialogsAllowReload()).toBe(false);
  document.body.innerHTML = '';
  expect(dialogsAllowReload()).toBe(true);
});
