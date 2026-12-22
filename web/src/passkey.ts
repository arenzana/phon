// SPDX-License-Identifier: AGPL-3.0-or-later
import { api } from './api';
import { t } from './i18n';

// Passkey ceremonies against /api/auth. The server sends standard WebAuthn
// JSON; newer browsers parse it natively, older ones get the manual path.
const b64uToBuf = (s: string) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(s.length / 4) * 4, '=')), (c) => c.charCodeAt(0)).buffer;
const bufToB64u = (b: ArrayBuffer) => btoa(String.fromCharCode(...new Uint8Array(b))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');

function creationOptions(pk: any): PublicKeyCredentialCreationOptions {
  const P = PublicKeyCredential as any;
  if (P.parseCreationOptionsFromJSON) return P.parseCreationOptionsFromJSON(pk);
  return { ...pk, challenge: b64uToBuf(pk.challenge), user: { ...pk.user, id: b64uToBuf(pk.user.id) },
    excludeCredentials: (pk.excludeCredentials ?? []).map((c: any) => ({ ...c, id: b64uToBuf(c.id) })) };
}
function requestOptions(pk: any): PublicKeyCredentialRequestOptions {
  const P = PublicKeyCredential as any;
  if (P.parseRequestOptionsFromJSON) return P.parseRequestOptionsFromJSON(pk);
  return { ...pk, challenge: b64uToBuf(pk.challenge), allowCredentials: (pk.allowCredentials ?? []).map((c: any) => ({ ...c, id: b64uToBuf(c.id) })) };
}
function toJSON(cred: any): any {
  if (typeof cred.toJSON === 'function') return cred.toJSON();
  const r = cred.response;
  const response: any = { clientDataJSON: bufToB64u(r.clientDataJSON) };
  if (r.attestationObject) { response.attestationObject = bufToB64u(r.attestationObject); response.transports = r.getTransports?.() ?? []; }
  if (r.authenticatorData) response.authenticatorData = bufToB64u(r.authenticatorData);
  if (r.signature) response.signature = bufToB64u(r.signature);
  if (r.userHandle) response.userHandle = bufToB64u(r.userHandle);
  return { id: cred.id, rawId: bufToB64u(cred.rawId), type: cred.type, response, clientExtensionResults: cred.getClientExtensionResults?.() ?? {}, authenticatorAttachment: cred.authenticatorAttachment ?? undefined };
}

interface Begin { ceremony: string; publicKey: any }

export const passkeysSupported = () => typeof PublicKeyCredential !== 'undefined' && !!navigator.credentials;

export async function signIn(): Promise<void> {
  const b = await api<Begin>('POST', '/api/auth/login/begin', {});
  const cred = await navigator.credentials.get({ publicKey: requestOptions(b.publicKey) });
  if (!cred) throw new Error('cancelled');
  await api('POST', '/api/auth/login/finish?ceremony=' + encodeURIComponent(b.ceremony), toJSON(cred));
}

/** Creates an account with an invite code, or the first account with the setup token. */
export async function register(name: string, by: { invite?: string; setup?: string }): Promise<void> {
  const b = await api<Begin>('POST', '/api/auth/register/begin', { name, invite: by.invite, setup_token: by.setup });
  const cred = await navigator.credentials.create({ publicKey: creationOptions(b.publicKey) });
  if (!cred) throw new Error('cancelled');
  await api('POST', '/api/auth/register/finish?ceremony=' + encodeURIComponent(b.ceremony), toJSON(cred));
}

/** Adds another passkey to the signed-in account. */
export async function addPasskey(name?: string): Promise<void> {
  const b = await api<Begin>('POST', '/api/auth/passkeys/begin', name ? { name } : {});
  const cred = await navigator.credentials.create({ publicKey: creationOptions(b.publicKey) });
  if (!cred) throw new Error('cancelled');
  await api('POST', '/api/auth/passkeys/finish?ceremony=' + encodeURIComponent(b.ceremony), toJSON(cred));
}

export const signOut = () => api('POST', '/api/auth/logout', {});

/** Signs in with an access code an admin made (App Review, no passkey at hand). */
export const signInWithCode = (username: string, code: string) =>
  api<void>('POST', '/api/auth/code', { username, code });

/**
 * Redeems a code for a device sign-in that lasts until it is revoked in
 * Settings › Account › Devices: a "Link a device" or recovery code, an
 * invite (with the new account's name) or an access code (with the
 * account's name). The browser keeps it as its cookie.
 */
export const redeemCode = (code: string, opts: { name?: string; username?: string } = {}) =>
  api<void>('POST', '/api/auth/device', { code, ...opts, device_name: deviceLabel(navigator.userAgent), cookie: true });

/** "Safari on iPhone", from a user agent. */
export function deviceLabel(ua: string): string {
  const os = /iPhone/.test(ua) ? 'iPhone' : /iPad/.test(ua) ? 'iPad' : /Android/.test(ua) ? 'Android' : /Mac OS X|Macintosh/.test(ua) ? 'Mac'
    : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : '';
  const br = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : '';
  if (/^(Phon|Wilco)\//.test(ua) || /CFNetwork/.test(ua)) return os ? t('signin.device.app', { os }) : t('signin.device.appOnly');
  return br && os ? t('signin.device.browser', { browser: br, os }) : br || os || t('signin.device.unknown');
}
