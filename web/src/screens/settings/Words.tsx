// SPDX-License-Identifier: AGPL-3.0-or-later
import { For, createSignal } from 'solid-js';
import { Group, Page, SubHeader, setSettings, settings } from './parts';
import { t } from '../../i18n';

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
      <SubHeader title={t('settings.words.title')} />
      <div style="font-size: 14px; color: var(--sub); line-height: 1.45; margin: 0 4px 16px">
        {t('settings.words.intro')}
      </div>
      <Group>{t('settings.words.yours')}</Group>
      <div class="box">
        <For each={words()} fallback={<div class="row" style="color: var(--faint)">{t('settings.words.none')}</div>}>
          {(w) => (
            <div class="row">
              <span style="flex: 1">{w}</span>
              <button class="link" aria-label={t('settings.words.a11y.remove', { word: w })} onClick={() => save(words().filter((x) => x !== w))}
                style="border: 0; background: none; font: inherit; color: var(--accent-text); font-weight: 600; cursor: pointer">{t('settings.words.remove')}</button>
            </div>
          )}
        </For>
        <form class="row" onSubmit={(e) => { e.preventDefault(); add(); }} style="gap: 10px">
          <input aria-label={t('settings.words.add')} value={draft()} onInput={(e) => setDraft(e.currentTarget.value)} placeholder={t('settings.words.add')} maxlength="40"
            style="flex: 1; min-width: 0; border: 0; background: none; font: inherit; color: var(--ink); outline: none" />
          <button type="submit" disabled={!draft().trim()} style="border: 0; background: none; font: inherit; color: var(--accent-text); font-weight: 600; cursor: pointer">{t('settings.words.addButton')}</button>
        </form>
      </div>
    </Page>
  );
}
