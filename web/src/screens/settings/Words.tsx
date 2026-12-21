// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, createSignal } from 'solid-js';
import { Group, Page, SubHeader, setSettings, settings } from './parts';

// Settings › Playback › Words to bleep: the user's own words, added to the
// built-in English and Spanish lists (design notes "Wake words and bleeping").
// Whole words; case and accents do not matter.
export function BleepWords() {
  const words = (): string[] => settings().audio?.bleep_words ?? [];
  const [draft, setDraft] = createSignal('');
  const save = (ws: string[]) => setSettings({ audio: { ...(settings().audio ?? {}), bleep_words: ws } });
  const add = () => {
    const w = draft().trim().slice(0, 40);
    if (!w || words().some((x) => x.toLowerCase() === w.toLowerCase()) || words().length >= 200) { setDraft(''); return; }
    save([...words(), w]);
    setDraft('');
  };
  return (
    <Page>
      <SubHeader title="Words to bleep" />
      <div style="font-size: 14px; color: var(--sub); line-height: 1.45; margin: 0 4px 16px">
        English and Spanish swearing is built in. Add words of your own; each counts as a whole word, whatever its case or accents. They are bleeped or muted as set in Playback, once the episode has a transcript.
      </div>
      <Group>Your words</Group>
      <div class="box">
        <For each={words()} fallback={<div class="row" style="color: var(--faint)">None yet</div>}>
          {(w) => (
            <div class="row">
              <span style="flex: 1">{w}</span>
              <button class="link" aria-label={'Remove ' + w} onClick={() => save(words().filter((x) => x !== w))}
                style="border: 0; background: none; font: inherit; color: var(--accent-text); font-weight: 600; cursor: pointer">Remove</button>
            </div>
          )}
        </For>
        <form class="row" onSubmit={(e) => { e.preventDefault(); add(); }} style="gap: 10px">
          <input aria-label="Add a word" value={draft()} onInput={(e) => setDraft(e.currentTarget.value)} placeholder="Add a word" maxlength="40"
            style="flex: 1; min-width: 0; border: 0; background: none; font: inherit; color: var(--ink); outline: none" />
          <button type="submit" disabled={!draft().trim()} style="border: 0; background: none; font: inherit; color: var(--accent-text); font-weight: 600; cursor: pointer">Add</button>
        </form>
      </div>
    </Page>
  );
}
