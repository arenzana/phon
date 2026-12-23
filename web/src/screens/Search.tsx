// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createEffect, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import { api, get, post, type DirectoryShow, type SearchResult, type Show as ShowT } from '../api';
import { library, online, refresh, setLibrary, showToast } from '../state';
import { link, navigate, query } from '../router';
import { Stroke, PLUS } from '../ui/icons';
import { showArt } from '../ui/shows';
import { ShowTiles, previewHref } from '../ui/ShowTiles';
import { TitleOrnament } from '../ui/TitleOrnament';
import { t } from '../i18n';

const RECENT = 'wilco.search.recent';
const CHEVRON = 'M9 5l7 7-7 7';
const label = 'font-size: 12px; font-weight: 700; letter-spacing: 1px; text-transform: uppercase; color: var(--sub)';
const smallBtn = 'height: 48px; border-radius: 16px; border: 0; box-shadow: 0 1px 3px rgba(23,21,26,0.08); background: var(--card); font: inherit; font-size: 15px; font-weight: 600; color: var(--ink); display: flex; align-items: center; justify-content: center; gap: 8px; cursor: pointer';

/** A feed address rather than words to search for. */
export function feedURL(text: string): string | null {
  const t = text.trim();
  if (/\s/.test(t) || !t) return null;
  if (/^(https?|feed|itpc|pcast):\/\//i.test(t)) return t.replace(/^(feed|itpc|pcast):\/\//i, 'https://');
  if (/^[\w-]+(\.[\w-]+)+\/\S*$/.test(t)) return 'https://' + t;
  return null;
}

const readRecent = (): string[] => { try { const v = JSON.parse(localStorage.getItem(RECENT) ?? '[]'); return Array.isArray(v) ? v : []; } catch { return []; } };
const initials = (s: string) => s.split(/\s+/).filter((w) => /\w/.test(w)).slice(0, 2).map((w) => w[0].toUpperCase()).join('');
const norm = (s: string) => s.trim().toLowerCase();

// Search: find a show and subscribe, by name or by feed URL. design canvas Search
export function Search() {
  const [q, setQ] = createSignal('');
  const [results, setResults] = createSignal<SearchResult[] | null>(null);
  const [searched, setSearched] = createSignal('');
  const [recent, setRecent] = createSignal<string[]>(readRecent());
  const [adding, setAdding] = createSignal('');
  let input!: HTMLInputElement, file!: HTMLInputElement, timer = 0, asked = 0;

  // Recommended by your shows, and Trending: once per visit (the server caches them).
  const [recs, setRecs] = createSignal<DirectoryShow[]>([]);
  const [trending, setTrending] = createSignal<DirectoryShow[]>([]);
  const [allTrending, setAllTrending] = createSignal(false);
  // Trending in the language most of the library is in.
  const lang = createMemo(() => {
    const n: Record<string, number> = {};
    for (const s of library()) { const l = (s.language ?? '').slice(0, 2).toLowerCase(); if (l) n[l] = (n[l] ?? 0) + 1; }
    // Ties go to the alphabetically first language, as in the app.
    return Object.entries(n).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))[0]?.[0] ?? '';
  });
  onSettled(() => { get<{ shows: DirectoryShow[] }>('/api/recommended').then((r) => setRecs(r.shows ?? []), () => {}); });
  createEffect(lang, (l) => {
    get<{ shows: DirectoryShow[] }>('/api/trending?max=25' + (l ? '&lang=' + l : '')).then((r) => { if (l === lang()) setTrending(r.shows ?? []); }, () => {});
  });
  const followed = (title: string) => library().find((s) => norm(s.title) === norm(title));
  const subscribed = (r: SearchResult | DirectoryShow) => {
    const id = (r as DirectoryShow).show_id;
    return (id ? library().find((s) => s.id === id) : undefined) ?? followed(r.title);
  };
  const via = (d: DirectoryShow) => { const b = d.recommended_by ?? []; return b.length ? (b.length > 1 ? t('search.viaMore', { show: b[0].title, n: b.length - 1 }) : t('search.via', { show: b[0].title })) : ''; };

  const remember = (text: string) => {
    const t = text.trim();
    if (!t) return;
    const next = [t, ...recent().filter((r) => norm(r) !== norm(t))].slice(0, 5);
    setRecent(next);
    try { localStorage.setItem(RECENT, JSON.stringify(next)); } catch { /* full or private mode */ }
  };
  const clearRecent = () => { setRecent([]); localStorage.removeItem(RECENT); };

  const run = async (text: string, keep = false) => {
    const q0 = text.trim(), n = ++asked;
    if (!q0 || feedURL(q0)) { setResults(null); setSearched(''); return; }
    try {
      const r = await get<SearchResult[]>('/api/search?q=' + encodeURIComponent(q0));
      if (n !== asked) return;
      setResults(r ?? []); setSearched(q0);
      if (keep) remember(q0);
    } catch {
      if (n !== asked) return;
      setResults([]); setSearched(q0);
      if (!online()) showToast({ text: t('common.error.offline') });
    }
  };
  const typed = (text: string) => {
    setQ(text);
    clearTimeout(timer);
    if (!text.trim()) { asked++; setResults(null); setSearched(''); return; }
    timer = window.setTimeout(() => run(text), 350);
  };
  onCleanup(() => clearTimeout(timer));
  const pick = (text: string) => { setQ(text); clearTimeout(timer); run(text, true); };

  const subscribe = async (url: string, open = false) => {
    if (adding()) return;
    setAdding(url);
    try {
      const sh = await post<ShowT>('/api/subscriptions', { feed_url: url });
      setLibrary((lib) => [...lib.filter((s) => s.id !== sh.id), sh]);
      showToast({ text: t('search.toast.subscribed') });
      if (open) navigate('/library/' + sh.id);
      refresh();
    } catch (e: any) {
      showToast({ text: !online() ? t('common.error.offline') : e?.status === 400 ? t('search.toast.notFeed') : t('common.error.failed') });
    } finally { setAdding(''); }
  };
  const submit = (ev: Event) => {
    ev.preventDefault();
    const url = feedURL(q());
    if (url) { subscribe(url, true); return; }
    clearTimeout(timer);
    run(q(), true);
    input.blur();
  };
  const pasted = (ev: ClipboardEvent) => {
    const url = feedURL(ev.clipboardData?.getData('text') ?? '');
    if (!url || q().trim()) return;
    ev.preventDefault();
    setQ(url);
    subscribe(url, true);
  };
  const byURL = async () => {
    const typedURL = feedURL(q());
    if (typedURL) { subscribe(typedURL, true); return; } // already in the field (shared to the app, or typed)
    input.focus();
    try {
      const url = feedURL(await navigator.clipboard.readText());
      if (url) { setQ(url); subscribe(url, true); }
    } catch { /* no clipboard access: the field is focused for typing or pasting */ }
  };
  const importOPML = async () => {
    const f = file.files?.[0];
    file.value = '';
    if (!f) return;
    try {
      const r = await api<{ added: number; skipped: string[] }>('POST', '/api/opml', undefined, f);
      showToast({ text: t('search.toast.added', { n: r.added }) });
      refresh();
    } catch (e: any) {
      showToast({ text: !online() ? t('common.error.offline') : e?.status === 400 ? t('search.toast.notOpml') : t('common.error.failed') });
    }
  };

  // The share target opens /search?url=…&text=…&title=…: a feed address goes
  // in the field, and a tap (Add by feed URL, or Go) subscribes; a page can
  // be shared to the app without anyone meaning to subscribe.
  onSettled(() => {
    const p = query(), parts = ['url', 'text', 'title'].map((k) => p.get(k) ?? '').filter(Boolean);
    const asked = p.get('q')?.trim();
    if (asked) { navigate('/search', { replace: true }); pick(asked); return; } // a recommended show's tile
    if (!parts.length) return;
    navigate('/search', { replace: true });
    const words = parts.join(' ').split(/\s+/);
    const url = words.map(feedURL).find(Boolean);
    if (url) { setQ(url); input.focus(); return; }
    const text = (p.get('text') || p.get('title') || p.get('url') || '').trim();
    if (text) pick(text);
  });

  const showing = () => results() !== null && !!q().trim();

  // A search or Trending result: open it when followed, else a Subscribe button. design canvas Search
  const Result = (p: { r: SearchResult | DirectoryShow }) => {
    const r = p.r;
    const have = () => subscribed(r);
    const meta = () => (r.episodes ? t('search.episodeCount', { n: r.episodes }) : '');
    const body = () => (
      <>
        <img src={have() ? showArt(have()!.id, 128) : r.image_url} alt="" loading="lazy" style="width: 64px; height: 64px; border-radius: 14px; object-fit: cover; flex-shrink: 0; background: var(--soft)" />
        <div style="flex: 1; min-width: 0">
          <Show when={r.author}><div class="ellipsis" style="font-size: 13px; color: var(--sub)">{r.author}</div></Show>
          <div style="font-size: 16px; font-weight: 600; line-height: 1.25; margin: 2px 0 3px">{r.title}</div>
          <Show when={meta()}><div style="font-size: 13px; color: var(--sub)">{meta()}</div></Show>
        </div>
      </>
    );
    return (
      <Show when={have()} fallback={
        <div data-show="new" style="background: var(--card); border-radius: 22px; padding: 14px 10px 14px 14px; display: flex; gap: 14px; align-items: center">
          <a {...link(previewHref(r.feed_url))} aria-label={r.title} style="flex: 1; min-width: 0; display: flex; gap: 14px; align-items: center; text-decoration: none; color: inherit">{body()}</a>
          <button class="rb acc" aria-label={t('search.a11y.subscribe', { title: r.title })} disabled={!!adding()} onClick={() => subscribe(r.feed_url)}
            style={{ width: '44px', height: '44px', 'border-radius': '22px', background: 'var(--accent)', color: 'var(--on-accent)', opacity: adding() === r.feed_url ? 0.6 : 1 }}>
            <Stroke d={PLUS} size={18} width={2.4} join={false} />
          </button>
        </div>
      }>
        {(s) => (
          <a {...link('/library/' + s().id)} data-show="followed" style="background: var(--card); border-radius: 22px; padding: 14px 10px 14px 14px; display: flex; gap: 14px; align-items: center; text-decoration: none; color: inherit">
            {body()}
            <span style="width: 44px; display: flex; justify-content: center; color: var(--faint)"><Stroke d={CHEVRON} size={16} width={2.2} /></span>
          </a>
        )}
      </Show>
    );
  };

  return (
    <div class="screen">
      <TitleOrnament tab="search" />
      <div style="display: flex; align-items: center; justify-content: space-between; min-height: 52px; padding: 8px 4px 4px">
        <h1 class="serif" style="font-size: 26px; letter-spacing: -0.3px; line-height: 1.1">{t('search.title')}</h1>
      </div>

      <form role="search" onSubmit={submit}>
        <label style="margin-top: 16px; height: 56px; border-radius: 28px; background: var(--card); border: 0; display: flex; align-items: center; gap: 10px; padding: 0 18px; box-shadow: 0 2px 8px rgba(28,26,23,0.05)">
          <svg style="width: 22px; height: 22px; color: var(--ink); flex-shrink: 0" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><path d="M17.5 11a6.5 6.5 0 1 1-13 0a6.5 6.5 0 1 1 13 0zM16 16l4.5 4.5" /></svg>
          <span style="position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0)">{t('search.a11y.field')}</span>
          <input ref={input} class="q" type="search" enterkeyhint="search" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder={t('search.placeholder')}
            value={q()} onInput={(ev) => typed(ev.currentTarget.value)} onPaste={pasted}
            style="flex: 1; min-width: 0; border: 0; outline: none; background: none; font: inherit; font-size: 17px; color: var(--ink); text-overflow: ellipsis" />
        </label>
      </form>

      <Show when={!showing()}>
        <div style="display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; margin-top: 14px">
          <button style={smallBtn} onClick={byURL} disabled={!!adding()}>
            <svg style="width: 18px; height: 18px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="var(--accent-text)" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1" /></svg>{t('search.addByUrl')}</button>
          <button style={smallBtn} onClick={() => file.click()}>
            <svg style="width: 18px; height: 18px" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="var(--accent-text)" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 4v11M7.5 10.5L12 15l4.5-4.5M5 19h14" /></svg>{t('search.importOpml')}</button>
          <input ref={file} type="file" accept=".opml,.xml,text/xml,text/x-opml,application/xml" hidden onChange={importOPML} />
        </div>

        <Show when={recent().length}>
          <div style="display: flex; align-items: baseline; justify-content: space-between; margin: 28px 8px 10px">
            <div style={label}>{t('search.recent')}</div>
            <button onClick={clearRecent} style="background: none; border: 0; font: inherit; font-size: 17px; color: var(--accent-text); cursor: pointer; height: 44px">{t('search.recent.clear')}</button>
          </div>
          <div style="background: var(--card); border-radius: 22px; overflow: hidden">
            <For each={recent()}>
              {(r, i) => (
                <button onClick={() => pick(r)}
                  style={{ width: '100%', height: '64px', display: 'flex', 'align-items': 'center', gap: '16px', padding: '0 20px', border: 0, 'border-top': i() ? '1px solid var(--line)' : '0', background: 'none', cursor: 'pointer', 'text-align': 'left', color: 'var(--ink)' }}>
                  <svg style="width: 24px; height: 24px; color: var(--sub); flex-shrink: 0" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 12a8.5 8.5 0 1 0 2.5-6M3.5 4v4h4M12 7.5V12l3 2" /></svg>
                  <span class="ellipsis" style="font-size: 18px; font-weight: 600">{r}</span>
                </button>
              )}
            </For>
          </div>
        </Show>

        <Show when={recs().length}>
          <div style={'margin: 28px 8px 10px; ' + label}>{t('search.recommended')}</div>
          <ShowTiles list={recs()} sub={via} />
        </Show>

        <Show when={trending().length}>
          <button onClick={() => setAllTrending(!allTrending())} aria-expanded={allTrending() ? 'true' : 'false'}
            style={'display: flex; align-items: center; gap: 6px; margin: 28px 8px 10px; padding: 0; height: 20px; border: 0; background: none; cursor: pointer; ' + label}>
            {t('search.trending')}
            <svg style={`width: 16px; height: 16px; color: var(--sub); transition: transform 0.2s; transform: rotate(${allTrending() ? 90 : 0}deg)`} viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d={CHEVRON} /></svg>
          </button>
          <div style="display: flex; flex-direction: column; gap: 10px">
            <For each={allTrending() ? trending() : trending().slice(0, 5)}>{(r) => <Result r={r} />}</For>
          </div>
        </Show>
      </Show>

      <Show when={showing()}>
        <div style="display: flex; flex-direction: column; gap: 10px; margin-top: 18px">
          <For each={results()}>{(r) => <Result r={r} />}</For>
          <Show when={results()!.length === 0 && searched()}>
            <div style="text-align: center; color: var(--sub); font-size: 15px; padding: 24px">{t('search.empty')}</div>
          </Show>
        </div>
      </Show>
    </div>
  );
}
