#!/usr/bin/env node
// Screenshots a page of the local dev app, signed in, at a device size.
// Development tool; drives headless Chrome over the DevTools protocol.
//
//   node web/tools/shot.mjs <path> <out.png> [--size 390x844] [--dpr 2]
//        [--js "code to run after load"] [--wait 1500] [--full] [--no-cookie] [--webauthn] [--dark]
//
// The session cookie is read from local/dev.cookie (made by `phon dev-seed`).
// Console errors and failed requests are printed, so a broken screen is noticed.
import { spawn } from 'node:child_process';
import { readFileSync, writeFileSync, mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..', '..');
const args = process.argv.slice(2);
const flag = (name, def) => { const i = args.indexOf('--' + name); return i >= 0 ? args[i + 1] : def; };
const [path, out] = args;
if (!path || !out) { console.error('usage: shot.mjs <path> <out.png> [--size WxH] [--dpr N] [--js code] [--wait ms] [--full]'); process.exit(2); }
const [w, h] = flag('size', '390x844').split('x').map(Number);
const dpr = Number(flag('dpr', '2'));
const wait = Number(flag('wait', '1500'));
const base = flag('base', 'http://localhost:5178');
const js = flag('js', '');
const cookie = readFileSync(join(root, 'local', 'dev.cookie'), 'utf8').trim();
const [cname, cvalue] = [cookie.slice(0, cookie.indexOf('=')), cookie.slice(cookie.indexOf('=') + 1)];

const port = 9300 + Math.floor(Math.random() * 500);
const chrome = spawn('/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', [
  '--headless=new', '--disable-gpu', '--no-first-run', '--hide-scrollbars', '--mute-audio',
  '--autoplay-policy=no-user-gesture-required',
  `--remote-debugging-port=${port}`, `--user-data-dir=${mkdtempSync(join(tmpdir(), 'phon-shot-'))}`, 'about:blank',
], { stdio: 'ignore' });

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function target() {
  for (let i = 0; i < 50; i++) {
    try {
      const list = await (await fetch(`http://127.0.0.1:${port}/json`)).json();
      const page = list.find((t) => t.type === 'page');
      if (page) return page.webSocketDebuggerUrl;
    } catch { /* not up yet */ }
    await sleep(100);
  }
  throw new Error('Chrome did not start');
}

try {
  const ws = new WebSocket(await target());
  await new Promise((r) => ws.addEventListener('open', r));
  let id = 0;
  const pending = new Map();
  const problems = [];
  ws.addEventListener('message', (m) => {
    const msg = JSON.parse(m.data);
    if (msg.id && pending.has(msg.id)) { pending.get(msg.id)(msg); pending.delete(msg.id); }
    if (msg.method === 'Runtime.exceptionThrown') problems.push('exception: ' + (msg.params.exceptionDetails.exception?.description ?? msg.params.exceptionDetails.text));
    if (msg.method === 'Runtime.consoleAPICalled' && msg.params.type === 'error') problems.push('console.error: ' + msg.params.args.map((a) => a.value ?? a.description).join(' '));
    if (msg.method === 'Log.entryAdded' && (msg.params.entry.level === 'error' || msg.params.entry.source === 'security')) problems.push(`log ${msg.params.entry.source}: ${msg.params.entry.text}`);
    if (msg.method === 'Network.responseReceived' && msg.params.response.status >= 400) problems.push(`HTTP ${msg.params.response.status} ${new URL(msg.params.response.url).pathname}`);
  });
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const n = ++id;
    pending.set(n, (msg) => (msg.error ? reject(new Error(method + ': ' + msg.error.message)) : resolve(msg.result)));
    ws.send(JSON.stringify({ id: n, method, params }));
  });
  await send('Runtime.enable');
  await send('Network.enable');
  await send('Page.enable');
  await send('Log.enable'); // CSP violations arrive here
  if (process.argv.includes('--webauthn')) { // a virtual platform authenticator, to run passkey flows headless
    await send('WebAuthn.enable');
    await send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });
  }
  if (!process.argv.includes('--no-cookie')) await send('Network.setCookie', { name: cname, value: cvalue, url: base, httpOnly: true });
  await send('Emulation.setDeviceMetricsOverride', { width: w, height: h, deviceScaleFactor: dpr, mobile: w < 768 });
  if (w < 768) await send('Emulation.setTouchEmulationEnabled', { enabled: true });
  if (process.argv.includes('--dark')) await send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: 'dark' }] });
  await send('Page.navigate', { url: base + path });
  await sleep(wait);
  if (js) {
    const r = await send('Runtime.evaluate', { expression: `(async () => { ${js} })()`, awaitPromise: true, userGesture: true, returnByValue: true });
    if (r.exceptionDetails) problems.push('js: ' + (r.exceptionDetails.exception?.description ?? r.exceptionDetails.text));
    else if (r.result?.value !== undefined) console.log('js result:', JSON.stringify(r.result.value));
    await sleep(Number(flag('after', '600')));
  }
  const shot = await send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: args.includes('--full') });
  writeFileSync(out, Buffer.from(shot.data, 'base64'));
  console.log(`saved ${out} (${w}x${h} @${dpr}x)`);
  for (const p of [...new Set(problems)]) console.log('PROBLEM', p);
  ws.close();
} finally {
  chrome.kill();
}
