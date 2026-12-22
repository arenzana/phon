// SPDX-License-Identifier: AGPL-3.0-or-later
import { Show, createSignal } from 'solid-js';
import { signIn, register, passkeysSupported, redeemCode } from '../passkey';
import { signedIn } from '../state';
import { navigate, query } from '../router';
import { ApiError } from '../api';
import { t } from '../i18n';

// Sign-in is by passkey. An invite link (?invite=…) or the first-run link
// (?setup=…) turns the screen into "create account". "Use a code" takes a
// one-time code from another signed-in device ("Link a device"), an admin's
// recovery code, or an access code (with its account name); an invite can
// also make an account without a passkey. Codes give this browser a device
// sign-in, listed under Settings › Account › Devices.
export function SignIn() {
  const invite = query().get('invite') ?? undefined;
  const setup = query().get('setup') ?? undefined;
  const joining = !!(invite || setup);
  // A recovery link (`phon auth recovery-code`): the code filled in; once
  // signed in, Settings › Account, to add a passkey for this address.
  const linked = query().get('code') ?? '';
  const [name, setName] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [withCode, setWithCode] = createSignal(!!linked);
  const [account, setAccount] = createSignal('');
  const [code, setCode] = createSignal(linked);

  const run = async (fn: () => Promise<void>) => {
    setBusy(true); setError('');
    try {
      await fn();
      await signedIn();
      navigate(linked && withCode() ? '/settings/account' : '/', { replace: true });
    } catch (e: any) {
      if (e instanceof ApiError) setError(e.status === 0 ? t('signin.error.offline') : e.status === 429 ? t('signin.error.tooMany') : e.status === 403 ? t('signin.error.linkGone') : t('signin.error.failed'));
      else if (e?.name !== 'NotAllowedError' && e?.name !== 'AbortError') setError(t('signin.error.failed'));
    } finally { setBusy(false); }
  };
  const field = 'height: 52px; border-radius: 18px; border: 0; background: var(--card); color: var(--ink); font: inherit; font-size: 17px; padding: 0 18px; box-shadow: 0 1px 2px rgba(23,21,26,0.04)';
  const quiet = 'background: none; border: 0; padding: 12px 8px; min-height: 44px; color: var(--sub); font: inherit; font-size: 15px; cursor: pointer; text-decoration: none';
  // Short codes (link, recovery) need nothing else; long ones are access
  // codes, which go with their account name.
  const longCode = () => code().replace(/[\s-]/g, '').length > 12;
  const codeReady = () => !!code().trim() && (!longCode() || !!account().trim());
  const button = 'height: 52px; border-radius: 26px; border: 0; background: var(--accent); color: var(--on-accent); font-size: 17px; font-weight: 600; cursor: pointer; width: 100%';

  return (
    <div style="min-height: 100%; display: flex; flex-direction: column; align-items: center; justify-content: center; padding: 32px 28px calc(32px + var(--safe-bottom)); background: var(--bg)">
      <div style="width: 100%; max-width: 340px; display: flex; flex-direction: column; align-items: center">
        <span class="phon-mark" aria-hidden="true" style="width: 88px; height: 88px" />
        <h1 class="serif" style="font-size: 40px; letter-spacing: -0.6px; margin-top: 22px">Phon</h1>
        <Show when={withCode()}>
          <form style="width: 100%; margin-top: 32px; display: flex; flex-direction: column; gap: 12px"
            onSubmit={(e) => { e.preventDefault(); if (codeReady()) run(() => redeemCode(code().trim(), longCode() ? { username: account().trim() } : {})); }}>
            <input aria-label={t('signin.code')} placeholder={t('signin.code')} autocomplete="one-time-code" autocapitalize="characters" spellcheck="false"
              value={code()} onInput={(e) => setCode(e.currentTarget.value)} style={field + '; font-family: ui-monospace, Menlo, monospace; letter-spacing: 1px'} />
            <Show when={longCode()}>
              <input aria-label={t('signin.accountName')} placeholder={t('signin.accountName')} autocomplete="username" autocapitalize="none" spellcheck="false" maxlength="64"
                value={account()} onInput={(e) => setAccount(e.currentTarget.value)} style={field} />
            </Show>
            <button class="acc" type="submit" disabled={busy() || !codeReady()} style={button + (codeReady() ? '' : '; opacity: 0.5')}>{t('signin.signIn')}</button>
            <p style="margin: 4px 4px 0; font-size: 13px; color: var(--sub); text-align: center">{t('signin.code.hint')}</p>
          </form>
        </Show>
        <Show when={!withCode()}>
          <Show when={passkeysSupported()} fallback={<p style="margin-top: 28px; color: var(--sub); text-align: center">{t('signin.noPasskeys')}</p>}>
            <Show when={joining} fallback={
              <button disabled={busy()} onClick={() => run(signIn)} style={button + '; margin-top: 36px'}>{t('signin.signIn')}</button>
            }>
              <form style="width: 100%; margin-top: 32px; display: flex; flex-direction: column; gap: 12px"
                onSubmit={(e) => { e.preventDefault(); if (name().trim()) run(() => register(name().trim(), { invite, setup })); }}>
                <input aria-label={t('signin.yourName')} placeholder={t('signin.yourName')} autocomplete="name" maxlength="64" value={name()} onInput={(e) => setName(e.currentTarget.value)}
                  style="height: 52px; border-radius: 18px; border: 0; background: var(--card); color: var(--ink); font: inherit; font-size: 17px; padding: 0 18px; box-shadow: 0 1px 2px rgba(23,21,26,0.04)" />
                <button class="acc" type="submit" disabled={busy() || !name().trim()} style={button + (name().trim() ? '' : '; opacity: 0.5')}>{t('signin.create')}</button>
              </form>
            </Show>
          </Show>
          <Show when={invite}>
            <Show when={!passkeysSupported()}>
              <input aria-label={t('signin.yourName')} placeholder={t('signin.yourName')} autocomplete="name" maxlength="64" value={name()} onInput={(e) => setName(e.currentTarget.value)}
                style={field + '; width: 100%; margin-top: 16px'} />
            </Show>
            <button type="button" disabled={busy() || !name().trim()} onClick={() => run(() => redeemCode(invite!, { name: name().trim() }))}
              style={quiet + '; margin-top: 8px' + (name().trim() ? '' : '; opacity: 0.5')}>{t('signin.createWithoutPasskey')}</button>
          </Show>
        </Show>
        <Show when={!joining}>
          <button type="button" onClick={() => { setWithCode(!withCode()); setError(''); }} style={quiet + '; margin-top: 8px'}>
            {withCode() ? t('signin.usePasskey') : t('signin.useCode')}
          </button>
        </Show>
        <div role="alert" style="min-height: 22px; margin-top: 16px; font-size: 15px; color: var(--sub)">{error()}</div>
        <a href="/privacy" style={quiet + '; margin-top: 12px; font-size: 13px'}>{t('signin.privacy')}</a>
      </div>
    </div>
  );
}
