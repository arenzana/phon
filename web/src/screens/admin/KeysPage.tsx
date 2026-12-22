// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createEffect, createSignal } from 'solid-js';
import { del, post, put } from '../../api';
import { navigate, route } from '../../router';
import { LOOK, type AiState, type AiTest } from '../../ui/ai';
import { failed } from '../settings/parts';
import type { Limits } from './ServerCard';
import { t, type PlainKey } from '../../i18n';
import { date, money } from '../../i18n/fmt';

// /admin/ai/keys: the two services Phon uses. The Anthropic key is stored
// encrypted and never shown again; a test makes one free request (a model
// list). The Desert Ant server key lives in the voz service's environment (DAL_API_KEY) and reaches it
// service when it starts, so here it only shows its state.
// design canvas AdminKeys
const BASE = '/api/admin/ai';
const GREEN = '#3E8A4E';
const RED = '#C23A22';
const AMBER = '#D08A1E';
const usd = money;
/** What an Anthropic key looks like, as the empty field's hint. Not a word. */
const KEY_SHAPE = 'sk-ant-…';

const KINDS: { id: string; name: string; sub: PlainKey; where: PlainKey }[] = [
  { id: 'anthropic', name: 'Anthropic', sub: 'admin.keys.kind.anthropic', where: 'admin.keys.where.anthropic' },
  { id: 'desertant', name: 'Desert Ant', sub: 'admin.keys.kind.desertant', where: 'admin.keys.where.desertant' },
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
    if (!anth().has_key) return { text: t('admin.keys.status.noKey'), fg: AMBER };
    const r = test();
    // r.detail comes from the server (provider errors), in English.
    if (r) return r.ok ? { text: t('admin.keys.status.working'), fg: GREEN } : { text: r.detail || t('admin.keys.status.notWorking'), fg: RED };
    if (anthErrors()) return { text: t('admin.keys.status.failed', { n: anthErrors() }), fg: AMBER };
    return { text: t('admin.keys.status.notChecked'), fg: 'var(--faint)' };
  };
  const daStatus = () => {
    if (!da().voz_up) return { text: t('admin.keys.status.notRunning'), fg: RED };
    if (da().licence_reachable === false) return { text: t('admin.keys.status.licenceUnreachable'), fg: RED };
    if (!da().server_key) return { text: t('admin.keys.status.devMode'), fg: AMBER };
    return { text: t('admin.keys.status.working'), fg: GREEN };
  };
  const provs = () => [
    { id: 'anthropic', key: anth().has_key ? (anth().last4 ? '••' + anth().last4 : '••••') : '', uses: t('admin.keys.uses.anthropic'), st: anthStatus() },
    { id: 'desertant', key: da().key_last4 ? '••' + da().key_last4 : '', uses: t('admin.keys.uses.desertant'), st: daStatus() },
  ];

  const runTest = async () => {
    setBusy(true);
    try { const r = await post<AiTest>(`${BASE}/test`, { provider: 'anthropic' }); setTest({ ...r, at: Date.now() }); } catch (e) { failed(e); } finally { setBusy(false); }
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
    if (!Number.isFinite(v) || v < 0) { failed(null, t('admin.keys.form.limitInvalid')); return; }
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
      <For each={s.list}>{(x) => <div style="background: var(--soft); border-radius: 16px; padding: 12px 14px"><div style="font-size: 20px; font-weight: 600; font-variant-numeric: tabular-nums">{x[0]}</div><div style="font-size: 12px; color: var(--sub); margin-top: 2px">{x[1]}</div></div>}</For>
    </div>
  );
  const Rows = (s: { list: [string, string][] }) => (
    <For each={s.list}>{(r) => <div style="display: flex; align-items: center; gap: 10px; padding: 10px 0; border-top: 1px solid var(--line); font-size: 14px"><span style="flex: 1">{r[0]}</span><span style="color: var(--sub); text-align: right">{r[1]}</span></div>}</For>
  );
  const Tags = (s: { list: string[] }) => (
    <div style="display: flex; flex-wrap: wrap; gap: 6px"><For each={s.list}>{(m) => <span class="tag" style="height: 26px; font-size: 13px">{m}</span>}</For></div>
  );
  const updated = () => (anth().updated_at ? t('admin.keys.added', { date: date(anth().updated_at!, { day: 'numeric', month: 'short' }) }) : t('admin.keys.apiKey'));

  return (
    <>
      <section class="card">
        <div style="display: flex; align-items: center; justify-content: space-between">
          <h2 class="h2">{t('admin.keys.title')}</h2>
          <button class="btn acc" onClick={() => openReplace(selected())} style="background: var(--accent); color: var(--on-accent)">{t('admin.keys.replaceA')}</button>
        </div>
        <div style="font-size: 13px; color: var(--sub); margin: 6px 0 10px">{t('admin.keys.intro')}</div>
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
            <h2 class="h2">{t('admin.keys.replaceA')}</h2>
            <button class="btn" onClick={() => setAdding(false)}>{t('common.cancel')}</button>
          </div>
          <div class="sub" style="margin: 18px 0 8px">{t('admin.keys.form.provider')}</div>
          <div style="display: grid; grid-template-columns: repeat(2, 1fr); gap: 8px">
            <For each={KINDS}>
              {(k) => (
                <button onClick={() => { setKind(k.id); setFormTest(null); }} aria-pressed={kind() === k.id ? 'true' : 'false'}
                  style={{ height: '64px', 'border-radius': '16px', border: kind() === k.id ? '2px solid var(--accent-line)' : '2px solid transparent', background: 'var(--soft)', font: 'inherit', color: 'var(--ink)', cursor: 'pointer', 'text-align': 'left', padding: '0 12px' }}>
                  <span style="display: block; font-size: 14px; font-weight: 600">{k.name}</span><span style="display: block; font-size: 12px; color: var(--sub)">{t(k.sub)}</span>
                </button>
              )}
            </For>
          </div>
          <Show when={kind() === 'anthropic'} fallback={
            <div style="font-size: 13px; color: var(--sub); line-height: 1.45; margin-top: 18px; padding: 12px 14px; border-radius: 14px; background: var(--soft)">
              {t('admin.keys.desertantNote', { where: t(KINDS[1].where) })}
            </div>
          }>
            <div class="sub" style="margin: 18px 0 8px">{t('admin.keys.apiKey')}</div>
            <input class="in" type="password" spellcheck="false" value={key()} onInput={(e) => { setKey(e.currentTarget.value); setFormTest(null); }} aria-label={t('admin.keys.apiKey')} placeholder={anth().has_key ? t('admin.keys.form.keep') : KEY_SHAPE} />
            <div style="font-size: 12px; color: var(--faint); margin-top: 6px">{t(KINDS[0].where)}</div>
            <div class="sub" style="margin: 18px 0 8px">{t('admin.keys.form.limit')}</div>
            <input class="in" inputmode="decimal" value={limit()} onInput={(e) => setLimit(e.currentTarget.value)} aria-label={t('admin.keys.form.a11y.limit')}
              placeholder={p.ai.month?.limit_micros ? t('admin.keys.form.limitBeyond', { amount: usd(p.ai.month.limit_micros) }) : t('admin.limits.none')} />
            <div style={{ display: 'flex', 'align-items': 'center', gap: '10px', 'margin-top': '18px', padding: '12px 14px', 'border-radius': '14px', background: 'var(--soft)' }}>
              <span class="dot" style={{ background: !formTest() ? 'var(--faint)' : formTest()!.ok ? GREEN : RED }} />
              <span style="flex: 1; font-size: 13px">{!formTest() ? t('admin.keys.form.testHint') : formTest()!.detail}</span>
              <button class="btn" onClick={runFormTest} disabled={busy() || !key().trim()} style="height: 32px">{t('admin.keys.form.test')}</button>
            </div>
            <div style="display: flex; justify-content: flex-end; gap: 10px; margin-top: 18px">
              <button class="btn acc" onClick={save} disabled={!canSave()} style="background: var(--accent); color: var(--on-accent)">{t('common.save')}</button>
            </div>
          </Show>
        </Show>

        <Show when={!adding() && selected() === 'anthropic'}>
          <div style="display: flex; align-items: center; gap: 14px">
            <Logo id="anthropic" size={48} />
            <div style="flex: 1"><h2 class="h2">Anthropic</h2><div style="font-size: 13px; color: var(--sub); margin-top: 2px">{updated()}</div></div>
            <span style={{ display: 'flex', 'align-items': 'center', gap: '6px', 'font-size': '13px', 'font-weight': 600, color: anthStatus().fg }}><span class="dot" style={{ background: anthStatus().fg }} />{anthStatus().text}</span>
          </div>
          <Stats list={[[usd(anthUsage().reduce((n, u) => n + u.cost_micros, 0)), t('admin.keys.stat.month')], [String(anthUsage().reduce((n, u) => n + u.calls, 0)), t('admin.keys.stat.calls')], [String(anthErrors()), t('admin.keys.stat.errors')]]} />
          <div class="sub" style="margin: 20px 0 6px">{t('admin.keys.usedBy')}</div>
          <Rows list={[[t('admin.keys.row.chapters'), (job('chapters')?.runs ?? 'Claude Sonnet 5.5') + (batch() ? ' · ' + t('admin.keys.batch') : '')], [t('admin.keys.row.sponsors'), job('sponsors')?.runs ?? 'Claude Haiku 5.5'],
            [t('admin.keys.row.limit'), capOf() ? usd(capOf()) : t('admin.keys.row.limitNone')]]} />
          <div class="sub" style="margin: 20px 0 6px">{t('admin.keys.models')}</div>
          <Tags list={['Claude Sonnet 5.5', 'Claude Haiku 5.5']} />
          <div style="display: flex; gap: 10px; margin-top: 22px; padding-top: 16px; border-top: 1px solid var(--line)">
            <button class="btn" onClick={runTest} disabled={busy() || !anth().has_key}>{t('admin.keys.testNow')}</button>
            <button class="btn" onClick={() => openReplace('anthropic')}>{t('admin.keys.replace')}</button>
            <span style="flex: 1" />
            <Show when={anth().has_key}><button class="btn" onClick={remove} style={{ color: RED }}>{removing() ? t('admin.keys.removeConfirm') : t('common.remove')}</button></Show>
          </div>
          <div style="font-size: 12px; color: var(--faint); margin-top: 10px">
            {test() ? t('admin.keys.lastChecked', { n: Math.max(0, Math.round((Date.now() - test()!.at) / 60000)) }) : t('admin.keys.noKeyNote')}
          </div>
        </Show>

        <Show when={!adding() && selected() === 'desertant'}>
          <div style="display: flex; align-items: center; gap: 14px">
            <Logo id="desertant" size={48} />
            <div style="flex: 1"><h2 class="h2">{LOOK.desertant.name}</h2><div style="font-size: 13px; color: var(--sub); margin-top: 2px">{t('admin.keys.da.sub')}</div></div>
            <span style={{ display: 'flex', 'align-items': 'center', gap: '6px', 'font-size': '13px', 'font-weight': 600, color: daStatus().fg }}><span class="dot" style={{ background: daStatus().fg }} />{daStatus().text}</span>
          </div>
          <Stats list={[[t('admin.keys.da.free'), t('admin.keys.stat.month')], [String(p.ai.edge?.devices ?? 0), t('admin.keys.da.devices')], [da().fallback_up ? t('admin.keys.da.up') : t('admin.keys.da.down'), t('admin.keys.da.fallback')]]} />
          <div class="sub" style="margin: 20px 0 6px">{t('admin.keys.usedBy')}</div>
          <Rows list={[[t('admin.keys.da.transcripts'), t('admin.keys.da.transcriptsVia')], [t('admin.keys.da.language'), 'Ear'], [t('admin.keys.da.speakers'), 'Who'],
            [t('admin.keys.da.licence'), !da().voz_up ? t('admin.keys.da.unknown') : da().licence_reachable === false ? t('admin.keys.da.unreachable') : t('admin.keys.da.reachable')],
            [t('admin.keys.da.serverKey'), da().server_key ? t('admin.keys.da.keySet') : t('admin.keys.da.keyUnset')]]} />
          <div class="sub" style="margin: 20px 0 6px">{t('admin.keys.models')}</div>
          <Tags list={['Voz', 'Ear', 'Who']} />
          <div style="font-size: 12px; color: var(--faint); margin-top: 16px; padding-top: 14px; border-top: 1px solid var(--line); line-height: 1.45">
            {t('admin.keys.da.privacy')}
          </div>
        </Show>
      </section>
    </>
  );
}
