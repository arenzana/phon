// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, Show, createSignal } from 'solid-js';
import { createRequest } from '../../request';
import { get, post, put } from '../../api';
import { link } from '../../router';
import { showToast } from '../../state';
import { COST_26H, LOOK, type AiJob, type AiModels, type AiState, workerLine } from '../../ui/ai';
import { failed } from '../settings/parts';
import type { Limits } from './ServerCard';
import type { AdminUser } from './Users';

// /admin/ai: the fixed AI stack (design notes "Simple AI configuration"). The
// month's spend against the hard stop, one row per job with what runs it and
// its monthly cost, the Batch switch, and the work done on people's devices.
// design canvas AdminAI
const BASE = '/api/admin/ai';
const RED = '#C23A22';
const GREEN = '#3E8A4E';
const AMBER = '#D08A1E';
const usd = (micros: number) => '$' + (micros / 1e6).toFixed(2);
const money = (v: number) => '$' + v.toFixed(2);

// The rows as designed: the language step is part of every transcript.
const ROWS: { id: string; job: string; name: string; how: (j: AiJob | undefined, batch: boolean) => string; when: string }[] = [
  { id: 'transcribe', job: 'transcribe', name: 'Transcripts', how: () => 'Desert Ant Voz, with the names from the feed', when: 'Your devices first, then this server · only when the feed has none' },
  { id: 'language', job: 'transcribe', name: 'Language', how: () => 'Desert Ant Ear', when: 'Before every transcript; the feed language is only a hint' },
  { id: 'speakers', job: 'speakers', name: 'Speakers', how: () => 'Desert Ant Who', when: 'After every transcript · shading in the transcript view' },
  { id: 'chapters', job: 'chapters', name: 'Chapters and name fixes', how: (j, b) => (j?.runs ?? 'Claude Sonnet') + (b ? ' · batch' : ''), when: 'Only when the publisher has no chapters' },
  { id: 'sponsors', job: 'sponsors', name: 'Sponsor reads', how: (j) => j?.runs ?? 'Claude Haiku', when: 'Every episode that gets a transcript' },
];
const DEADLINES = [15, 30, 60, 120, 240, 480, 1440];
const WORKER_NAMES: Record<string, string> = { voz: 'Voz', parakeet: 'Parakeet' };
const FAMILIES = ['haiku', 'sonnet', 'opus'];
const title = (f: string) => f.charAt(0).toUpperCase() + f.slice(1);
const day = (ms?: number) => (ms ? new Date(ms).toLocaleDateString([], { day: 'numeric', month: 'short', year: 'numeric' }) : '');
const wait = (m: number) => (m === 0 ? 'At once' : m % 60 === 0 ? (m / 60 === 1 ? '1 hour' : `${m / 60} hours`) : `${m} minutes`);

export function AiPage(p: { ai: AiState; setAi: (s: AiState) => void; limits: Limits | null; setLimits: (l: Limits) => void }) {
  const [capEdit, setCapEdit] = createSignal<string | null>(null);

  // One basis for every number: the hours that actually get AI (queued or
  // played episodes and "Always" shows, last 30 days); prices are per 26 h.
  const hours = () => p.ai.ai_hours_month ?? 0;
  const scale = () => hours() / 26;
  const batch = () => p.ai.batch !== false;
  const cap = () => p.ai.month?.limit_micros ?? p.limits?.ai_month_micros ?? 0;
  const spent = () => p.ai.month?.spent_micros ?? 0;
  const costOf = (job: string) => {
    const c = COST_26H[job];
    return c ? (batch() && c.batch != null ? c.batch : c.cost) * scale() : 0;
  };
  const total = () => costOf('chapters') + costOf('sponsors');
  const projected = () => Math.round(total() * 1e6);
  const over = () => cap() > 0 && projected() > cap();
  const pct = (micros: number) => (cap() > 0 ? Math.min(100, Math.round((micros / cap()) * 100)) : 0) + '%';
  const job = (id: string) => p.ai.jobs.find((j) => j.id === id);
  const note = () => {
    if (!cap()) return `No hard stop. The AI jobs cost about ${money(total())} a month.`;
    if (over()) return 'Over the limit: jobs would pause before the month ends. Raise the limit or turn Batch on.';
    const head = Math.max(0, Math.round((1 - projected() / cap()) * 100));
    const at = total() > 0 ? ` The limit is reached at about ${Math.round((hours() * cap() / 1e6) / total())} hours a month that get AI.` : '';
    return `${head}% headroom.${at}` + (p.ai.month?.prefetch === false ? ' Near the limit: new episodes are no longer prepared ahead.' : '');
  };

  const saveCap = async () => {
    const v = Number((capEdit() ?? '').replace(/[$,\s]/g, ''));
    if (!Number.isFinite(v) || v < 0) { showToast({ text: 'Enter an amount in dollars' }); return; }
    try {
      p.setLimits(await put<Limits>('/api/admin/limits', { ai_month_micros: Math.round(v * 1e6) }));
      p.setAi({ ...p.ai, month: p.ai.month ? { ...p.ai.month, limit_micros: Math.round(v * 1e6) } : p.ai.month });
      setCapEdit(null);
    } catch (e) { failed(e); }
  };
  const settings = async (body: Record<string, unknown>) => {
    try { p.setAi(await put<AiState>(`${BASE}/settings`, body)); } catch (e) { failed(e); }
  };
  const edge = () => p.ai.edge;
  const share = () => {
    const e = edge();
    return e && e.transcripts_month ? Math.round((e.jobs_month / e.transcripts_month) * 100) + '%' : '0%';
  };
  const anth = () => p.ai.keys.anthropic;
  const da = () => p.ai.keys.desertant;
  const daLine = () => (!da().voz_up ? 'voz is not running' : !da().server_key ? 'no server key (dev mode)' : da().licence_reachable === false ? 'server key · licence check unreachable' : 'server key · licence check OK');
  const daDot = () => (!da().voz_up || da().licence_reachable === false ? RED : !da().server_key ? AMBER : GREEN);

  const Switch = (s: { on: boolean }) => (
    <span class={{ acc: s.on }} style={{ width: '40px', height: '24px', 'border-radius': '12px', background: s.on ? 'var(--accent)' : 'var(--soft2)', position: 'relative', 'flex-shrink': 0, display: 'inline-block' }}>
      <span style={{ position: 'absolute', top: '2px', left: s.on ? '18px' : '2px', width: '20px', height: '20px', 'border-radius': '10px', background: '#FFFFFF', 'box-shadow': '0 1px 2px rgba(0,0,0,.2)' }} />
    </span>
  );
  const Deadline = (s: { value: number; key: string; label: string }) => (
    <select class="field" aria-label={s.label} value={String(s.value)} onChange={(e) => settings({ [s.key]: Number(e.currentTarget.value) })}
      style="width: auto; height: 32px; border-radius: 16px; padding: 0 12px; font-size: 14px; color: var(--sub); background: var(--soft); border: 0; font-variant-numeric: tabular-nums; cursor: pointer">
      <For each={[...new Set([...DEADLINES, s.value])].sort((a, b) => a - b)}>{(m) => <option value={m}>{wait(m)}</option>}</For>
    </select>
  );

  return (
    <>
      <section class="card ai-month" style="grid-column: 1 / -1; display: flex; align-items: center; gap: 28px">
        <div style="flex: 1; min-width: 0">
          <div style="display: flex; align-items: baseline; gap: 12px; flex-wrap: wrap">
            <h2 class="h2">AI this month</h2>
            <span style="font-size: 14px; color: var(--sub); font-variant-numeric: tabular-nums">
              {usd(spent())} spent · projected <b style={{ color: over() ? RED : 'var(--ink)' }}>{usd(projected())}</b>{cap() ? ` of ${usd(cap())}` : ''}
            </span>
          </div>
          <div style="position: relative; height: 10px; border-radius: 5px; background: var(--soft); margin-top: 14px; overflow: hidden">
            <div style={{ position: 'absolute', left: 0, top: 0, bottom: 0, width: pct(projected()), background: over() ? RED : 'var(--accent-line)', opacity: 0.28 }} />
            <div style={{ position: 'absolute', left: 0, top: 0, bottom: 0, width: pct(spent()), background: over() ? RED : 'var(--accent-line)' }} />
          </div>
          <div style="font-size: 12px; color: var(--faint); margin-top: 8px">{note()}</div>
        </div>
        <div class="ai-divider" style="width: 1px; align-self: stretch; background: var(--line)" />
        <div class="ai-cap" style="width: 300px; flex-shrink: 0">
          <div class="sub" style="margin: 0">Hard stop</div>
          <div style="display: flex; align-items: center; gap: 10px; margin-top: 8px">
            <Show when={capEdit() !== null} fallback={
              <button class="btn" onClick={() => setCapEdit(cap() ? (cap() / 1e6).toFixed(2) : '')} style="font-variant-numeric: tabular-nums; white-space: nowrap; flex-shrink: 0">
                {cap() ? `${usd(cap())} a month` : 'No limit'}
              </button>
            }>
              <input class="field" aria-label="Monthly AI limit in dollars" inputmode="decimal" value={capEdit()!} onInput={(e) => setCapEdit(e.currentTarget.value)}
                onKeyDown={(e) => { if (e.key === 'Enter') saveCap(); if (e.key === 'Escape') setCapEdit(null); }} style="width: 90px" autofocus />
              <button class="btn acc" onClick={saveCap} style="background: var(--accent); color: var(--on-accent)">Save</button>
            </Show>
            <span style="font-size: 12px; color: var(--sub); line-height: 1.35">AI jobs pause at the limit. Feed transcripts and publisher chapters still work.</span>
          </div>
        </div>
      </section>

      <section class="card">
        <div style="display: flex; align-items: baseline; justify-content: space-between; gap: 10px">
          <h2 class="h2">Jobs</h2>
          <span style="font-size: 13px; color: var(--sub)">At about {Math.round(hours())} hours a month that get AI</span>
        </div>
        <For each={ROWS}>
          {(r, i) => {
            const j = () => job(r.job);
            const look = () => LOOK[j()?.provider ?? (r.job === 'chapters' || r.job === 'sponsors' ? 'anthropic' : 'desertant')];
            const cost = () => (COST_26H[r.id] ? money(costOf(r.id)) + ' /mo' : 'Free');
            const fails = () => (r.id === 'language' ? 0 : j()?.failures ?? 0);
            return (
              <div style={{ display: 'flex', 'align-items': 'center', gap: '14px', padding: '14px 0', 'border-top': i() ? '1px solid var(--line)' : '0', 'margin-top': '4px' }}>
                <span style={{ width: '40px', height: '40px', 'border-radius': '12px', background: look().bg, color: look().fg, display: 'flex', 'align-items': 'center', 'justify-content': 'center', 'font-weight': 700, 'font-size': '14px', 'flex-shrink': 0 }}>{look().ini}</span>
                <span style="flex: 1; min-width: 0">
                  <span style="display: block; font-size: 15px; font-weight: 600">{r.name}</span>
                  <Show when={p.ai.models?.tasks[r.id]} fallback={<span style="display: block; font-size: 13px; color: var(--sub); margin-top: 2px">{r.how(j(), batch())}</span>}>
                    <ModelPick models={p.ai.models!} task={r.id} batch={r.id === 'chapters' && batch()} pick={(choice) => settings({ models: { [r.id]: choice } })} />
                  </Show>
                  <span style="display: block; font-size: 12px; color: var(--faint); margin-top: 2px">{r.when}<Show when={fails()}><span style={{ color: RED }}> · {fails()} failed this month</span></Show></span>
                </span>
                <span style="font-size: 15px; font-weight: 600; font-variant-numeric: tabular-nums; white-space: nowrap">{cost()}</span>
              </div>
            );
          }}
        </For>
        <button onClick={() => settings({ batch: !batch() })} role="switch" aria-checked={batch() ? 'true' : 'false'}
          style="display: flex; align-items: center; gap: 12px; width: 100%; border: 0; background: var(--soft); border-radius: 14px; padding: 10px 14px; margin-top: 8px; font: inherit; color: var(--ink); cursor: pointer; text-align: left">
          <span style="flex: 1; font-size: 13px"><b style="font-weight: 600">Batch chapters</b> <span style="color: var(--sub)">· half price; chapters can take a few hours to appear</span></span>
          <Switch on={batch()} />
        </button>
        <Show when={p.ai.models}>
          <ModelChecks models={p.ai.models!} check={async () => { try { p.setAi(await post<AiState>(`${BASE}/models/check`, {})); } catch (e) { failed(e); } }} />
        </Show>
        <Show when={(p.ai.workers ?? []).some((w) => w.status !== 'off')}>
          <div class="sub" style="margin: 16px 0 4px">Speech workers</div>
          <For each={(p.ai.workers ?? []).filter((w) => w.status !== 'off')}>
            {(w) => (
              <div style="display: flex; align-items: center; gap: 10px; padding: 8px 0; font-size: 14px" title={w.error ?? ''}>
                <span class="dot" style={{ background: w.status === 'online' ? GREEN : w.status === 'busy' ? AMBER : 'var(--faint)' }} />
                <b style="font-weight: 600">{WORKER_NAMES[w.name] ?? w.name}</b>
                <span class="ellipsis" style="flex: 1; min-width: 0; color: var(--faint); font-size: 13px">{w.url_host}</span>
                <span style={{ 'font-size': '13px', color: w.status === 'offline' ? 'var(--faint)' : 'var(--sub)', 'white-space': 'nowrap' }}>{workerLine(w)}</span>
              </div>
            )}
          </For>
        </Show>
        <Show when={(p.ai.speakers?.unlabelled ?? 0) > 0}>
          <div style="display: flex; align-items: baseline; gap: 10px; padding: 8px 0; font-size: 14px">
            <span class="dot" style={{ background: AMBER }} />
            <b style="font-weight: 600; white-space: nowrap">Speaker labels</b>
            <span style="flex: 1; min-width: 0; color: var(--sub); font-size: 13px">
              {p.ai.speakers!.unlabelled} {p.ai.speakers!.unlabelled === 1 ? 'transcript has' : 'transcripts have'} no speakers
              {(p.ai.speakers!.reasons ?? []).length ? ': ' + p.ai.speakers!.reasons!.map((r) => `${r.reason} (${r.count})`).join(', ') : ''}
            </span>
          </div>
        </Show>
      </section>

      <section class="card">
        <h2 class="h2">On your devices</h2>
        <div style="font-size: 13px; color: var(--sub); margin-top: 6px; line-height: 1.4">iPhones and iPads transcribe while charging, Macs when idle, and send the result here for everyone. The server takes over after the deadline.</div>
        <Show when={edge()}>
          <div style="display: grid; grid-template-columns: repeat(3, 1fr); gap: 10px; margin-top: 14px">
            <For each={[{ v: String(edge()!.jobs_month), l: 'Transcripts this month' }, { v: String(edge()!.devices), l: 'Devices' }, { v: share(), l: 'Done on devices' }]}>
              {(t) => <div style="background: var(--soft); border-radius: 16px; padding: 12px 14px"><div style="font-size: 22px; font-weight: 600; font-variant-numeric: tabular-nums">{t.v}</div><div style="font-size: 12px; color: var(--sub); margin-top: 2px">{t.l}</div></div>}
            </For>
          </div>
          <button onClick={() => settings({ edge: !edge()!.enabled })} role="switch" aria-checked={edge()!.enabled ? 'true' : 'false'}
            style="display: flex; align-items: center; gap: 12px; width: 100%; padding: 12px 0; border: 0; border-top: 1px solid var(--line); margin-top: 14px; background: none; font: inherit; font-size: 14px; color: var(--ink); cursor: pointer; text-align: left">
            <span style="flex: 1">Use people's devices for transcripts<span style="display: block; font-size: 12px; color: var(--faint); margin-top: 2px">Each person can also turn it off in Settings</span></span>
            <Switch on={edge()!.enabled} />
          </button>
          <div style="display: flex; align-items: center; gap: 12px; padding: 12px 0; border-top: 1px solid var(--line); font-size: 14px">
            <span style="flex: 1">Deadline for new episodes<span style="display: block; font-size: 12px; color: var(--faint); margin-top: 2px">Then this server transcribes it</span></span>
            <Deadline value={edge()!.deadline_minutes} key="edge_deadline_minutes" label="Deadline for new episodes" />
          </div>
          <div style="display: flex; align-items: center; gap: 12px; padding: 12px 0; border-top: 1px solid var(--line); font-size: 14px">
            <span style="flex: 1">Deadline for "Always" shows<span style="display: block; font-size: 12px; color: var(--faint); margin-top: 2px">Pressing play hands it to the server at once</span></span>
            <Deadline value={edge()!.always_deadline_minutes} key="edge_always_deadline_minutes" label="Deadline for Always shows" />
          </div>
          <For each={edge()!.engines.filter((r) => r.status === 'suspended')}>
            {(r) => <div style={{ 'font-size': '13px', color: RED, padding: '4px 0' }}>{r.engine} {r.version} suspended after {r.fails} failed spot checks</div>}
          </For>
        </Show>
        <div class="sub" style="margin: 16px 0 8px">Keys</div>
        <div style="display: flex; flex-wrap: wrap; gap: 8px">
          <a {...link('/admin/ai/keys?p=anthropic')} style="height: 32px; padding: 0 12px; border-radius: 16px; background: var(--soft); display: flex; align-items: center; gap: 8px; font-size: 13px; text-decoration: none; color: var(--ink)">
            <span class="dot" style={{ background: anth().has_key ? GREEN : AMBER }} /><b style="font-weight: 600">Anthropic</b><span style="color: var(--sub)">{anth().has_key ? (anth().last4 ? '••' + anth().last4 : '••••') : 'no key'}</span>
          </a>
          <a {...link('/admin/ai/keys?p=desertant')} style="height: 32px; padding: 0 12px; border-radius: 16px; background: var(--soft); display: flex; align-items: center; gap: 8px; font-size: 13px; text-decoration: none; color: var(--ink)">
            <span class="dot" style={{ background: daDot() }} /><b style="font-weight: 600">Desert Ant</b><span style="color: var(--sub)">{daLine()}</span>
          </a>
          <a class="btn" {...link('/admin/ai/keys')} style="height: 32px; display: inline-flex; align-items: center; text-decoration: none">Manage</a>
        </div>
      </section>

      <Covered Switch={Switch} />
    </>
  );
}

// A task's model: "Sonnet (latest) → Claude Sonnet 5.5, since <date>", and
// a menu to follow a family's newest model or pin one Anthropic lists.
function ModelPick(p: { models: AiModels; task: string; batch: boolean; pick: (choice: string) => void }) {
  const t = () => p.models.tasks[p.task];
  const pinned = () => {
    const ids = p.models.available.map((m) => m.id);
    return t().latest || ids.includes(t().choice) ? p.models.available : [{ id: t().choice, display_name: t().choice, created_at: 0 }, ...p.models.available];
  };
  return (
    <>
      <span style="display: flex; align-items: center; gap: 8px; flex-wrap: wrap; font-size: 13px; color: var(--sub); margin-top: 2px">
        <span>{t().label}{t().latest && t().since ? `, since ${day(t().since)}` : ''}{p.batch ? ' · batch' : ''}{t().price_estimated ? ' · cost estimated' : ''}</span>
        <select class="field" aria-label="Model" value={t().choice} onChange={(e) => p.pick(e.currentTarget.value)}
          style="width: auto; height: 26px; border-radius: 13px; padding: 0 10px; font-size: 12px; color: var(--sub); background: var(--soft); border: 0; cursor: pointer">
          <For each={FAMILIES}>{(f) => <option value={'latest:' + f}>{title(f)} (latest)</option>}</For>
          <For each={pinned()}>{(m) => <option value={m.id}>{m.display_name || m.id}{m.lifecycle === 'deprecated' ? ' (deprecated)' : ''}</option>}</For>
        </select>
      </span>
      <Show when={t().warning}><span style={{ display: 'block', 'font-size': '12px', color: AMBER, 'margin-top': '2px' }}>{t().warning}</span></Show>
    </>
  );
}

// When the "latest" models were last checked, canary failures, and the
// switch history.
function ModelChecks(p: { models: AiModels; check: () => void }) {
  const fails = () => FAMILIES.map((f) => ({ f, s: p.models.families[f] })).filter((x) => x.s?.canary_error);
  return (
    <div style="margin-top: 12px; font-size: 12px; color: var(--faint); line-height: 1.5">
      <div style="display: flex; align-items: center; gap: 8px; flex-wrap: wrap">
        <span style="flex: 1; min-width: 0">
          {p.models.checked_at ? `Latest models checked ${day(p.models.checked_at)}` : 'Latest models not checked yet: the built-in ones are used'}
          <Show when={p.models.error}><span style={{ color: AMBER }}> · {p.models.error}</span></Show>
        </span>
        <button class="btn" onClick={() => p.check()} style="height: 26px; font-size: 12px">Check now</button>
      </div>
      <For each={fails()}>
        {(x) => <div style={{ color: AMBER }}>{title(x.f)}: staying on {x.s.name}; {x.s.candidate} failed its check ({x.s.canary_error}). Tried again tomorrow.</div>}
      </For>
      <Show when={p.models.history.length}>
        <details style="margin-top: 4px">
          <summary style="cursor: pointer">Model history</summary>
          <For each={p.models.history.slice(0, 10)}>
            {(h) => <div style="font-variant-numeric: tabular-nums">{day(h.at)} · {title(h.family)}: {h.error ? `${h.to} not used (${h.error})` : `${h.from} → ${h.to}`}</div>}
          </For>
        </details>
      </Show>
    </div>
  );
}

// Who the server's Anthropic key pays for (design notes "Who pays for AI"): only
// shows a covered person follows get server-paid chapters, sponsor reads and
// speaker names. Others can use their own key in the app; their results are
// shared with everyone only when trusted. Admins are always covered.
function Covered(p: { Switch: (s: { on: boolean }) => any }) {
  const [users, { mutate }] = createRequest(() => get<AdminUser[]>('/api/admin/users'));
  const set = async (u: AdminUser, body: { covered: boolean; trusted: boolean }) => {
    try {
      const f = await put<{ covered: boolean; trusted: boolean }>(`/api/admin/users/${u.id}/ai`, body);
      mutate((us) => us?.map((x) => (x.id === u.id ? { ...x, ai_covered: f.covered, ai_trusted: f.trusted } : x)));
    } catch (e) { failed(e); }
  };
  const row = 'display: flex; align-items: center; gap: 12px; padding: 10px 0; border-top: 1px solid var(--line); font-size: 14px';
  const btn = 'border: 0; background: none; padding: 0; cursor: pointer; display: flex; align-items: center; gap: 8px; font: inherit; font-size: 12px; color: var(--sub)';
  return (
    <section class="card">
      <h2 class="h2">Who the server pays for</h2>
      <div style="font-size: 13px; color: var(--sub); margin-top: 6px; line-height: 1.4">Chapters, sponsor reads and speaker names use this server's Anthropic key only for shows a covered person follows. Others can add their own key in the app. What their key makes is shared with everyone only if you trust them.</div>
      <div style="margin-top: 10px">
        <For each={users() ?? []}>
          {(u) => (
            <div style={row}>
              <span style="flex: 1; min-width: 0" class="ellipsis">{u.name}{u.is_admin ? <span style="color: var(--faint)"> · admin</span> : ''}</span>
              <button style={btn} role="switch" aria-checked={!!u.ai_covered ? 'true' : 'false'} aria-label={`Covered: ${u.name}`} disabled={u.is_admin}
                onClick={() => set(u, { covered: !u.ai_covered, trusted: !!u.ai_trusted })}>Covered <p.Switch on={!!u.ai_covered} /></button>
              <button style={btn} role="switch" aria-checked={!!u.ai_trusted ? 'true' : 'false'} aria-label={`Trusted: ${u.name}`} disabled={u.is_admin || !!u.ai_covered}
                onClick={() => set(u, { covered: !!u.ai_covered, trusted: !u.ai_trusted })}>Trusted <p.Switch on={!!u.ai_trusted} /></button>
            </div>
          )}
        </For>
      </div>
    </section>
  );
}
