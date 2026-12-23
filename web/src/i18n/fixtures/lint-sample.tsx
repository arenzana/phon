// SPDX-License-Identifier: AGPL-3.0-or-later
// Input for lint.test.ts: what the hard-coded text check must and must not flag.
declare const showToast: (t: { text: string }) => void;
declare const t: (k: string) => string;
declare const played: boolean;
export const Sample = () => (
  <div>
    Hello there
    <button aria-label="Close it" title={t('x.y')} class="not-ui" />
    <input placeholder="Type here" />
    <span>{played ? 'Played' : 'Unplayed'}</span>
    <span>Phon</span>
    <span>{t('ok.key')}</span>
    {/* i18n-ignore */}
    <span>Ignored on purpose</span>
    <b onClick={() => { showToast({ text: 'Saved' }); confirm('Really?'); }}>{`Count: ${1}`}</b>
  </div>
);
