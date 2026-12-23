// SPDX-License-Identifier: AGPL-3.0-or-later
// A question with two answers, as a small centred dialog (the browser's
// confirm() has only OK and Cancel). ask() resolves with the chosen answer's
// value, or null when dismissed (Escape, a tap outside, the optional cancel button). Rendered once by App (AskHost).
import { Show, createSignal, onCleanup, onSettled } from 'solid-js';
import { Portal } from '@solidjs/web';

interface Question<T> { title: string; message?: string; primary: { label: string; value: T }; secondary: { label: string; value: T }; cancel?: string }
const [open, setOpen] = createSignal<(Question<any> & { done: (v: any) => void }) | null>(null);

export function ask<T>(q: Question<T>): Promise<T | null> {
  open()?.done(null);
  return new Promise((resolve) => setOpen({ ...q, done: (v: T | null) => { setOpen(null); resolve(v); } }));
}

function Dialog(p: { q: Question<any> & { done: (v: any) => void } }) {
  let panel!: HTMLElement;
  const key = (e: KeyboardEvent) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); p.q.done(null); } };
  onSettled(() => { window.addEventListener('keydown', key, true); panel.querySelector('button')?.focus(); });
  onCleanup(() => window.removeEventListener('keydown', key, true));
  const btn = 'height: 44px; border: 0; border-radius: 22px; font: inherit; font-size: 15px; font-weight: 600; cursor: pointer; padding: 0 18px';
  return (
    <Portal>
      <div style="position: fixed; inset: 0; z-index: 90; font-family: var(--sans); color: var(--ink)">
        <div aria-hidden="true" onClick={() => p.q.done(null)} style="position: absolute; inset: 0; background: rgba(23,21,26,0.4); animation: ep-fade 0.18s ease-out" />
        <section ref={panel} role="alertdialog" aria-modal="true" aria-label={p.q.title}
          style="position: absolute; left: 50%; top: 50%; transform: translate(-50%, -50%); width: min(340px, calc(100% - 48px)); box-sizing: border-box; border-radius: 24px; background: var(--card); padding: 22px 20px 18px; box-shadow: 0 40px 90px -20px rgba(10,14,26,0.45); animation: ep-fade 0.15s ease-out">
          <h2 style="margin: 0; font-size: 17px; font-weight: 600; text-align: center">{p.q.title}</h2>
          <Show when={p.q.message}><p style="margin: 8px 0 0; font-size: 14px; color: var(--sub); text-align: center">{p.q.message}</p></Show>
          <div style="display: flex; flex-direction: column; gap: 8px; margin-top: 18px">
            <button onClick={() => p.q.done(p.q.primary.value)} style={`${btn}; background: var(--accent); color: var(--on-accent, #fff)`}>{p.q.primary.label}</button>
            <button onClick={() => p.q.done(p.q.secondary.value)} style={`${btn}; background: var(--soft); color: var(--ink)`}>{p.q.secondary.label}</button>
            <Show when={p.q.cancel}><button onClick={() => p.q.done(null)} style={`${btn}; background: transparent; color: var(--sub)`}>{p.q.cancel}</button></Show>
          </div>
        </section>
      </div>
    </Portal>
  );
}

export function AskHost() {
  return <Show when={open()}>{(q) => <Dialog q={q()} />}</Show>;
}
