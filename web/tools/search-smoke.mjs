// Smoke test: tap a show in every Search section (Recommended, Trending,
// results), followed and not followed; each must open a show page
// (/library/{id}) or a preview (/show?feed=…), never stay on Search.
//
//   node web/tools/search-smoke.mjs <chromium|webkit> [local/dev.cookie] [http://localhost:8180]
//   Q="this week in tech" node web/tools/search-smoke.mjs webkit   # a query that finds a followed show
//
// Needs playwright-core (PLAYWRIGHT_CORE=/path/to/playwright-core/index.js)
// and its browsers (PW_CHROMIUM, PW_WEBKIT override the executables).
import { readFileSync } from 'node:fs';
const pw = (await import(process.env.PLAYWRIGHT_CORE || 'playwright-core')).default;
const [engine = 'chromium', cookieFile = 'local/dev.cookie', base = 'http://localhost:8180'] = process.argv.slice(2);
const cookie = readFileSync(cookieFile, 'utf8').trim().split('=');
const exe = { webkit: process.env.PW_WEBKIT, chromium: process.env.PW_CHROMIUM };
const browser = await pw[engine].launch(exe[engine] ? { executablePath: exe[engine] } : {});
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, colorScheme: 'dark', hasTouch: true, isMobile: engine === 'chromium' });
await ctx.addCookies([{ name: cookie[0], value: cookie.slice(1).join('='), domain: new URL(base).hostname, path: '/' }]);
const page = await ctx.newPage();
const errs = [];
page.on('pageerror', (e) => errs.push('pageerror: ' + String(e).slice(0, 200)));
const results = [];
const opened = async () => {
  await page.waitForTimeout(1500);
  const u = new URL(page.url());
  const title = await page.locator('h1').first().textContent().catch(() => '');
  return { path: u.pathname + u.search, title: (title || '').trim().slice(0, 40) };
};
const ok = (r) => /^\/library\/\d+$/.test(r.path) || r.path.startsWith('/show?');
async function trySection(name, scope, query) {
  for (const kind of ['followed', 'new']) {
    await page.goto(base + '/search', { waitUntil: 'load' });
    await page.waitForTimeout(1800);
    if (query) { await page.fill('input.q', query); await page.waitForTimeout(2500); }
    if (name === 'Trending') { const more = page.getByRole('button', { name: /Trending/ }); if (await more.count()) await more.click(); await page.waitForTimeout(300); }
    const items = await page.locator(`${scope} [data-show="${kind}"]`).all();
    if (!items.length) { results.push({ name, kind, skip: 'none in list' }); continue; }
    const el = kind === 'new' && !(await items[0].evaluate((n) => n.tagName === 'A')) ? items[0].locator('a').first() : items[0];
    const label = ((await el.getAttribute('aria-label')) || (await el.textContent()) || '').trim().slice(0, 30);
    await el.scrollIntoViewIfNeeded();
    await el.tap();
    const r = await opened();
    results.push({ name, kind, item: label, ...r, pass: ok(r) && r.title !== 'Search' });
  }
}
await trySection('Recommended', '.hs');
await trySection('Trending', 'div[style*="flex-direction:column"]');
await trySection('Results', 'div[style*="flex-direction:column"]', process.env.Q || 'podcast');
console.table(results);
if (errs.length) console.log(errs.join('\n'));
const bad = results.filter((r) => r.pass === false);
console.log(engine, bad.length ? `FAIL ${bad.length}` : 'PASS');
await browser.close();
process.exit(bad.length ? 1 : 0);
