// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createEffect, createSignal } from 'solid-js';
import { del, post, put } from '../../api';
import { navigate, route } from '../../router';
import { LOOK, type AiState, type AiTest } from '../../ui/ai';
import { failed } from '../settings/parts';
import type { Limits } from './ServerCard';

// /admin/ai/keys: the two services Phon uses. The Anthropic key is stored
// encrypted and never shown again; a test makes one free request (a model
// list). The Desert Ant server key lives in the voz service's environment (DAL_API_KEY) and reaches it
// service when it starts, so here it only shows its state.
// design canvas AdminKeys
const BASE = '/api/admin/ai';
const GREEN = '#3E8A4E';
const RED = '#C23A22';
const AMBER = '#D08A1E';
const usd = (micros: number) => '$' + (micros / 1e6).toFixed(2);

const KINDS = [
  { id: 'anthropic', name: 'Anthropic', sub: 'Chapters, sponsors', where: 'From console.anthropic.com › API keys' },
  { id: 'desertant', name: 'Desert Ant', sub: 'Voz, Ear, Who', where: 'From platform.desertant.com › API keys (a server key)' },
];

export function KeysPage(p: { ai: AiState; setAi: (s: AiState) => void; limits: Limits | null; setLimits: (l: Limits) => void }) {
  const params = () => new URLSearchParams(route().split('?')[1] ?? '');
  // The selected provider follows the address (?p=); every pick also navigates there.
  const [selected, setSelected] = createSignal<string>(() => (params().get('p') === 'desertant' ? 'desertant' : 'anthropic'));
  // Until a choice is made here: the form is open for ?add, or while there is no Anthropic key,
  // for the selected provider, with the current spend cap.
  const [addingChoice, setAdding] = createSignal<boolean | null>(null);
  const adding = () => addingChoice() ?? (params().has('add') || !p.ai.keys.anthropic.has_key);
  const [kindChoice, setKind] = createSignal<string | null>(null);
  const kind = () => kindChoice() ?? selected();
  const [key, setKey] = createSignal('');
  const [limitChoice, setLimit] = createSignal<string | null>(null);
  const [test, setTest] = createSignal<(AiTest & { at: number }) | null>(null);
  const [formTest, setFormTest] = createSignal<AiTest | null>(null);
  const [busy, setBusy] = createSignal(false);
  const [removing, setRemoving] = createSignal(false);

  const anth = () => p.ai.keys.anthropic;
  const da = () => p.ai.keys.desertant;
  const capOf = () => p.ai.provider_limits?.anthropic ?? 0;
  const limit = () => limitChoice() ?? (capOf() ? (capOf() / 1e6).toFixed(2) : '');
  const anthUsage = () => p.ai.usage.filter((u) => u.provider === 'anthropic');
  const anthErrors = () => (p.ai.failures?.chapters ?? 0) + (p.ai.failures?.sponsors ?? 0);
  const job = (id: string) => p.ai.jobs.find((j) => j.id === id);
  const batch = () => p.ai.batch !== false;

  const anthStatus = () => {
    if (!anth().has_key) return { text: 'No key', fg: AMBER };
    const t = test();
    if (t) return t.ok ? { text: 'Working', fg: GREEN } : { text: t.detail || 'Not working', fg: RED };
    if (anthErrors()) return { text: `${anthErrors()} failed`, fg: AMBER };
    return { text: 'Not checked', fg: 'var(--faint)' };
  };
  const daStatus = () => {
    if (!da().voz_up) return { text: 'Not running', fg: RED };
    if (da().licence_reachable === false) return { text: 'Licence check unreachable', fg: RED };
    if (!da().server_key) return { text: 'Dev mode', fg: AMBER };
    return { text: 'Working', fg: GREEN };
  };
  const provs = () => [
    { id: 'anthropic', key: anth().has_key ? (anth().last4 ? '••' + anth().last4 : '••••') : '', uses: 'Chapters and name fixes, Sponsor reads', st: anthStatus() },
    { id: 'desertant', key: da().key_last4 ? '••' + da().key_last4 : '', uses: 'Transcripts, language and speakers · free', st: daStatus() },
  ];

  const runTest = async () => {
    setBusy(true);
    try { const t = await post<AiTest>(`${BASE}/test`, { provider: 'anthropic' }); setTest({ ...t, at: Date.now() }); } catch (e) { failed(e); } finally { setBusy(false); }
  };
  // Check Anthropic when it is opened (one free request), at most every ten minutes.
  createEffect(() => ({ id: selected(), due: !adding() && anth().has_key && Date.now() - (test()?.at ?? 0) > 600_000 }), ({ id, due }, prev) => {
    if (prev && prev.id === id) return; // only when another provider is opened
    setRemoving(false);
    if (id === 'anthropic' && due) void runTest();
  });

  const openReplace = (id: string) => {
    setKind(id); setKey(''); setFormTest(null);
    setLimit(capOf() ? (capOf() / 1e6).toFixed(2) : '');
    setAdding(true);
  };
  const runFormTest = async () => {
    setBusy(true);
    try { setFormTest(await post<AiTest>(`${BASE}/test`, { provider: 'anthropic', key: key().trim() })); } catch (e) { failed(e); } finally { setBusy(false); }
  };
  const canSave = () => !busy() && kind() === 'anthropic' && (key().trim() !== '' || (anth().has_key && limit().trim() !== (capOf() ? (capOf() / 1e6).toFixed(2) : '')));
  const save = async () => {
    const v = limit().trim() === '' ? 0 : Number(limit().replace(/[$,\s]/g, ''));
    if (!Number.isFinite(v) || v < 0) { failed(null, 'Enter the limit in dollars, or leave it empty'); return; }
    setBusy(true);
    try {
      const s = await put<AiState>(`${BASE}/keys/anthropic`, { key: key().trim(), limit_micros: Math.round(v * 1e6) });
      p.setAi(s);
      if (formTest()) setTest({ ...formTest()!, at: Date.now() });
      setAdding(false); setSelected('anthropic');
      navigate('/admin/ai/keys?p=anthropic', { replace: true });
    } catch (e) { failed(e); } finally { setBusy(false); }
  };
  const remove = async () => {
    if (!removing()) { setRemoving(true); return; }
    try { p.setAi(await del<AiState>(`${BASE}/keys/anthropic`)); setTest(null); setRemoving(false); } catch (e) { failed(e); }
  };

  const Logo = (s: { id: string; size: number }) => (
    <span style={{ width: s.size + 'px', height: s.size + 'px', 'border-radius': s.size > 40 ? '14px' : '12px', background: LOOK[s.id].bg, color: LOOK[s.id].fg, display: 'flex', 'align-items': 'center', 'justify-content': 'center', 'font-weight': 700, 'font-size': s.size > 40 ? '18px' : '15px', 'flex-shrink': 0 }}>{LOOK[s.id].ini}</span>
  );
  const Stats = (s: { list: [string, string][] }) => (
    <div style="display: grid; grid-template-columns: repeat(3, 1fr); gap: 10px; margin-top: 18px">
      <For each={s.list}>{(t) => <div style="background: var(--soft); border-radius: 16px; padding: 12px 14px"><div style="font-size: 20px; font-weight: 600; font-variant-numeric: tabular-nums">{t[0]}</div><div style="font-size: 12px; color: var(--sub); margin-top: 2px">{t[1]}</div></div>}</For>
    </div>
  );
  const Rows = (s: { list: [string, string][] }) => (
    <For each={s.list}>{(r) => <div style="display: flex; align-items: center; gap: 10px; padding: 10px 0; border-top: 1px solid var(--line); font-size: 14px"><span style="flex: 1">{r[0]}</span><span style="color: var(--sub); text-align: right">{r[1]}</span></div>}</For>
  );
  const Tags = (s: { list: string[] }) => (
    <div style="display: flex; flex-wrap: wrap; gap: 6px"><For each={s.list}>{(m) => <span class="tag" style="height: 26px; font-size: 13px">{m}</span>}</For></div>
  );
  const updated = () => (anth().updated_at ? 'API key · added ' + new Date(anth().updated_at!).toLocaleDateString(undefined, { day: 'numeric', month: 'short' }) : 'API key');

  return (
    <>
      <section class="card">
        <div style="display: flex; align-items: center; justify-content: space-between">
          <h2 class="h2">Keys</h2>
          <button class="btn acc" onClick={() => openReplace(selected())} style="background: var(--accent); color: var(--on-accent)">Replace a key</button>
        </div>
        <div style="font-size: 13px; color: var(--sub); margin: 6px 0 10px">Phon uses two services. Keys are encrypted and never shown again; only the last four characters appear here.</div>
        <For each={provs()}>
          {(pr) => {
            const on = () => !adding() && selected() === pr.id;
            return (
              <button aria-pressed={on() ? 'true' : 'false'} onClick={() => { setAdding(false); setSelected(pr.id); navigate('/admin/ai/keys?p=' + pr.id, { replace: true }); }}
                style={{ display: 'flex', 'align-items': 'center', gap: '14px', width: '100%', 'text-align': 'left', border: 0, font: 'inherit', color: 'var(--ink)', cursor: 'pointer', background: on() ? 'var(--tint)' : 'transparent', 'border-radius': '18px', padding: '12px 14px', 'margin-top': '4px' }}>
                <Logo id={pr.id} size={40} />
                <span style="flex: 1; min-width: 0">
                  <span style="display: flex; align-items: center; gap: 8px"><span style="font-size: 15px; font-weight: 600">{LOOK[pr.id].name}</span><span style="font-size: 13px; color: var(--faint); font-variant-numeric: tabular-nums">{pr.key}</span></span>
                  <span style="display: block; font-size: 12px; color: var(--sub); margin-top: 2px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis">{pr.uses}</span>
                </span>
                <span style={{ display: 'flex', 'align-items': 'center', gap: '6px', 'font-size': '13px', 'font-weight': 600, color: pr.st.fg, 'white-space': 'nowrap' }}><span class="dot" style={{ background: pr.st.fg }} />{pr.st.text}</span>
              </button>
            );
          }}
        </For>
      </section>

      <section class="card">
        <Show when={adding()}>
          <div style="display: flex; align-items: center; justify-content: space-between">
            <h2 class="h2">Replace a key</h2>
            <button class="btn" onClick={() => setAdding(false)}>Cancel</button>
          </div>
          <div class="sub" style="margin: 18px 0 8px">Provider</div>
          <div style="display: grid; grid-template-columns: repeat(2, 1fr); gap: 8px">
            <For each={KINDS}>
              {(k) => (
                <button onClick={() => { setKind(k.id); setFormTest(null); }} aria-pressed={kind() === k.id ? 'true' : 'false'}
                  style={{ height: '64px', 'border-radius': '16px', border: kind() === k.id ? '2px solid var(--accent-line)' : '2px solid transparent', background: 'var(--soft)', font: 'inherit', color: 'var(--ink)', cursor: 'pointer', 'text-align': 'left', padding: '0 12px' }}>
                  <span style="display: block; font-size: 14px; font-weight: 600">{k.name}</span><span style="display: block; font-size: 12px; color: var(--sub)">{k.sub}</span>
                </button>
              )}
            </For>
          </div>
          <Show when={kind() === 'anthropic'} fallback={
            <div style="font-size: 13px; color: var(--sub); line-height: 1.45; margin-top: 18px; padding: 12px 14px; border-radius: 14px; background: var(--soft)">
              The Desert Ant server key is given to the voz service in its environment (DAL_API_KEY) when it starts, so it is never stored here. To replace it, change it there and restart voz. {KINDS[1].where}.
            </div>
          }>
            <div class="sub" style="margin: 18px 0 8px">API key</div>
            <input class="in" type="password" spellcheck="false" value={key()} onInput={(e) => { setKey(e.currentTarget.value); setFormTest(null); }} aria-label="API key" placeholder={anth().has_key ? 'Leave empty to keep the current key' : 'sk-ant-…'} />
            <div style="font-size: 12px; color: var(--faint); margin-top: 6px">{KINDS[0].where}</div>
            <div class="sub" style="margin: 18px 0 8px">Monthly limit for this provider (optional)</div>
            <input class="in" inputmode="decimal" value={limit()} onInput={(e) => setLimit(e.currentTarget.value)} aria-label="Monthly limit in dollars"
              placeholder={p.ai.month?.limit_micros ? `No limit beyond the server's ${usd(p.ai.month.limit_micros)}` : 'No limit'} />
            <div style={{ display: 'flex', 'align-items': 'center', gap: '10px', 'margin-top': '18px', padding: '12px 14px', 'border-radius': '14px', background: 'var(--soft)' }}>
              <span class="dot" style={{ background: !formTest() ? 'var(--faint)' : formTest()!.ok ? GREEN : RED }} />
              <span style="flex: 1; font-size: 13px">{!formTest() ? 'Test the key before saving: one free request.' : formTest()!.detail}</span>
              <button class="btn" onClick={runFormTest} disabled={busy() || !key().trim()} style="height: 32px">Test</button>
            </div>
            <div style="display: flex; justify-content: flex-end; gap: 10px; margin-top: 18px">
              <button class="btn acc" onClick={save} disabled={!canSave()} style="background: var(--accent); color: var(--on-accent)">Save</button>
            </div>
          </Show>
        </Show>

        <Show when={!adding() && selected() === 'anthropic'}>
          <div style="display: flex; align-items: center; gap: 14px">
            <Logo id="anthropic" size={48} />
            <div style="flex: 1"><h2 class="h2">Anthropic</h2><div style="font-size: 13px; color: var(--sub); margin-top: 2px">{updated()}</div></div>
            <span style={{ display: 'flex', 'align-items': 'center', gap: '6px', 'font-size': '13px', 'font-weight': 600, color: anthStatus().fg }}><span class="dot" style={{ background: anthStatus().fg }} />{anthStatus().text}</span>
          </div>
          <Stats list={[[usd(anthUsage().reduce((n, u) => n + u.cost_micros, 0)), 'This month'], [String(anthUsage().reduce((n, u) => n + u.calls, 0)), 'Calls'], [String(anthErrors()), 'Errors']]} />
          <div class="sub" style="margin: 20px 0 6px">Used by</div>
          <Rows list={[['Chapters and name fixes', (job('chapters')?.runs ?? 'Claude Sonnet 5.5') + (batch() ? ' · batch' : '')], ['Sponsor reads', job('sponsors')?.runs ?? 'Claude Haiku 5.5'],
            ['Monthly limit', capOf() ? usd(capOf()) : 'None beyond the server\'s']]} />
          <div class="sub" style="margin: 20px 0 6px">Models available</div>
          <Tags list={['Claude Sonnet 5.5', 'Claude Haiku 5.5']} />
          <div style="display: flex; gap: 10px; margin-top: 22px; padding-top: 16px; border-top: 1px solid var(--line)">
            <button class="btn" onClick={runTest} disabled={busy() || !anth().has_key}>Test now</button>
            <button class="btn" onClick={() => openReplace('anthropic')}>Replace key</button>
            <span style="flex: 1" />
            <Show when={anth().has_key}><button class="btn" onClick={remove} style={{ color: RED }}>{removing() ? 'Remove the key?' : 'Remove'}</button></Show>
          </div>
          <div style="font-size: 12px; color: var(--faint); margin-top: 10px">
            {test() ? `Last checked ${Math.max(0, Math.round((Date.now() - test()!.at) / 60000))} minutes ago.` : 'Chapters and sponsor reads stop without a key.'}
          </div>
        </Show>

        <Show when={!adding() && selected() === 'desertant'}>
          <div style="display: flex; align-items: center; gap: 14px">
            <Logo id="desertant" size={48} />
            <div style="flex: 1"><h2 class="h2">Desert Ant</h2><div style="font-size: 13px; color: var(--sub); margin-top: 2px">Server key · the apps use their own</div></div>
            <span style={{ display: 'flex', 'align-items': 'center', gap: '6px', 'font-size': '13px', 'font-weight': 600, color: daStatus().fg }}><span class="dot" style={{ background: daStatus().fg }} />{daStatus().text}</span>
          </div>
          <Stats list={[['Free', 'This month'], [String(p.ai.edge?.devices ?? 0), 'Apple devices'], [da().fallback_up ? 'Up' : 'Down', 'Parakeet fallback']]} />
          <div class="sub" style="margin: 20px 0 6px">Used by</div>
          <Rows list={[['Transcripts', 'Voz · on devices, then here'], ['Language', 'Ear'], ['Speakers', 'Who'],
            ['Licence check', !da().voz_up ? 'Unknown' : da().licence_reachable === false ? 'Unreachable' : 'Reachable'],
            ['Server key', da().server_key ? 'Set, from the environment' : 'Not set: dev mode']]} />
          <div class="sub" style="margin: 20px 0 6px">Models available</div>
          <Tags list={['Voz', 'Ear', 'Who']} />
          <div style="font-size: 12px; color: var(--faint); margin-top: 16px; padding-top: 14px; border-top: 1px solid var(--line); line-height: 1.45">
            Each call sends Desert Ant an install ID, app, model, version and platform. No audio or text leaves this server. To replace the key, change DAL_API_KEY in voz's environment and restart voz.
          </div>
        </Show>
      </section>
    </>
  );
}
