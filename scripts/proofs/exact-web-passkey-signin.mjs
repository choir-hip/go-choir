#!/usr/bin/env node
/**
 * Rerunnable browser proof for Exact Web passkey sign-in (cookie session).
 *
 * Starts the real cmd/auth against a throwaway SQLite DB, a stub maild listener
 * (never sends real mail), and a same-origin local HTTPS server for choir.news:<PORT>
 * with a throwaway self-signed cert. Builds Exact Web with --local https://choir.news:<PORT>
 * so the shipped `auth.passkey choir.news` grant is never widened.
 *
 * Chromium (CDP virtual authenticator, --host-resolver-rules=MAP choir.news 127.0.0.1):
 *   1. Opens sign-in screen; verifies recovery link and NO reviewer password field on bare name.
 *   2. Creates an account using the 8-digit code captured by stub maild + passkey ceremony.
 *   3. Verifies /auth/session is authenticated, reload stays signed in via HttpOnly+Secure
 *      cookies (checked via CDP Network.getAllCookies), and localStorage / sessionStorage /
 *      IndexedDB / document.cookie contain no `choir_sk_` (nor non-HttpOnly session cookies).
 *   4. Signs out via UI; verifies /auth/session is signed out and Sign in returns.
 *   5. Opens sign-in, starts ceremony, cancels once; verifies no session leaked.
 *   6. Signs in again with the created passkey; verifies session + reload + HttpOnly+Secure
 *      cookies + zero `/auth/app/` or `/auth/api-keys` requests + zero `choir_sk_`.
 *
 * WebKit (Playwright has no virtual authenticator or host-resolver-rules):
 *   Confirms the sign-in form renders cleanly (email field, recovery link, no reviewer
 *   password field). Ceremony in Safari is NOT proved here.
 *
 * Usage:
 *   EXACT2=... node scripts/proofs/exact-web-passkey-signin.mjs [--keep] [--reuse-dir DIR] [--out DIR]
 */
import { execFileSync, spawn } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, '../..');
const EXACT2 = process.env.EXACT2 || path.join(REPO_ROOT, 'mobile/.exact-src');
if (!fs.existsSync(EXACT2)) {
  throw new Error(`EXACT2 not found at ${EXACT2}; set EXACT2=/path/to/mobile/.exact-src`);
}

const args = process.argv.slice(2);
const keep = args.includes('--keep');
const reuseIdx = args.indexOf('--reuse-dir');
const reuseDir = reuseIdx >= 0 && args[reuseIdx + 1] ? path.resolve(args[reuseIdx + 1]) : null;
const outIdx = args.indexOf('--out');
const outDir = outIdx >= 0 && args[outIdx + 1] ? path.resolve(args[outIdx + 1]) : null;
if (outDir) fs.mkdirSync(outDir, { recursive: true });

function normalizePw(mod) {
  return mod?.chromium ? mod : mod?.default?.chromium ? mod.default : mod;
}

async function loadPlaywright() {
  if (process.env.PLAYWRIGHT_PATH) return normalizePw(await import(process.env.PLAYWRIGHT_PATH));
  const pkgCandidates = [path.join(REPO_ROOT, 'frontend/package.json')];
  try {
    const commonDir = execFileSync('git', ['rev-parse', '--git-common-dir'], { cwd: REPO_ROOT, encoding: 'utf8' }).trim();
    const absCommon = path.resolve(REPO_ROOT, commonDir);
    if (path.basename(absCommon) === '.git') {
      pkgCandidates.push(path.join(path.dirname(absCommon), 'frontend/package.json'));
    }
  } catch { /* ignore */ }
  for (const pkg of pkgCandidates) {
    if (!fs.existsSync(pkg)) continue;
    try {
      const req = createRequire(pkg);
      return normalizePw(await import(req.resolve('@playwright/test')));
    } catch { /* try next */ }
  }
  try {
    const req = createRequire(import.meta.url);
    return normalizePw(await import(req.resolve('playwright')));
  } catch {
    throw new Error('Playwright not found: install frontend dependencies or set PLAYWRIGHT_PATH=/path/to/playwright/index.mjs');
  }
}

function freePort() {
  return new Promise((resolve, reject) => {
    const s = net.createServer();
    s.unref();
    s.on('error', reject);
    s.listen(0, '127.0.0.1', () => {
      const addr = s.address();
      s.close(() => resolve(addr.port));
    });
  });
}

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.wasm': 'application/wasm',
  '.plan': 'application/vnd.exact.plan',
  '.png': 'image/png',
  '.svg': 'image/svg+xml',
  '.woff2': 'font/woff2',
  '.txt': 'text/plain; charset=utf-8',
};

function assert(cond, msg) {
  if (!cond) throw new Error(`PROOF FAIL: ${msg}`);
}

async function waitForHealth(url, timeoutMs = 15000) {
  const end = Date.now() + timeoutMs;
  while (Date.now() < end) {
    try {
      const r = await fetch(url);
      if (r.ok) return;
    } catch { /* retry */ }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`Timed out waiting for ${url}`);
}

async function readBody(req) {
  const chunks = [];
  for await (const c of req) chunks.push(c);
  return Buffer.concat(chunks);
}

async function checkNoBearerLeak(page, label) {
  const leak = await page.evaluate(async () => {
    const hits = [];
    try {
      for (let i = 0; i < localStorage.length; i += 1) {
        const k = localStorage.key(i);
        const v = localStorage.getItem(k) || '';
        if (String(k).includes('choir_sk_') || v.includes('choir_sk_')) hits.push(`localStorage:${k}`);
      }
    } catch (e) { hits.push(`localStorage_err:${e}`); }
    try {
      for (let i = 0; i < sessionStorage.length; i += 1) {
        const k = sessionStorage.key(i);
        const v = sessionStorage.getItem(k) || '';
        if (String(k).includes('choir_sk_') || v.includes('choir_sk_')) hits.push(`sessionStorage:${k}`);
      }
    } catch (e) { hits.push(`sessionStorage_err:${e}`); }
    try {
      if ((document.cookie || '').includes('choir_sk_')) hits.push('document.cookie:choir_sk_');
      if (/(?:^|;\s*)(choir_access|choir_refresh)=/.test(document.cookie || '')) hits.push('document.cookie:session_not_httponly');
    } catch (e) { hits.push(`cookie_err:${e}`); }
    try {
      if (indexedDB.databases) {
        const dbs = await indexedDB.databases();
        for (const info of dbs) {
          if (!info.name) continue;
          const db = await new Promise((res, rej) => {
            const req = indexedDB.open(info.name);
            req.onsuccess = () => res(req.result);
            req.onerror = () => rej(req.error);
          });
          const names = Array.from(db.objectStoreNames);
          for (const sname of names) {
            const tx = db.transaction(sname, 'readonly');
            const store = tx.objectStore(sname);
            const all = await new Promise((res, rej) => {
              const req = store.getAll();
              req.onsuccess = () => res(req.result);
              req.onerror = () => rej(req.error);
            });
            for (const item of all) {
              const text = typeof item === 'string' ? item : (() => { try { return JSON.stringify(item); } catch { return ''; } })();
              if (text.includes('choir_sk_')) hits.push(`idb:${info.name}/${sname}`);
            }
          }
          db.close();
        }
      }
    } catch (e) { hits.push(`idb_err:${e}`); }
    return hits;
  });
  assert(leak.length === 0, `${label}: found choir_sk_ or storage error: ${leak.join(', ')}`);
}

async function pageSession(page) {
  return page.evaluate(async () => {
    const r = await fetch('/auth/session', { credentials: 'include' });
    const body = await r.json().catch(() => ({}));
    return { status: r.status, body };
  });
}

async function waitForSession(page, expectedAuth, timeoutMs = 15000) {
  const end = Date.now() + timeoutMs;
  let last = null;
  while (Date.now() < end) {
    last = await pageSession(page);
    if (last.body?.authenticated === expectedAuth) return last;
    await page.waitForTimeout(150);
  }
  throw new Error(`PROOF FAIL: timed out waiting for /auth/session authenticated=${expectedAuth}; last=${JSON.stringify(last)}`);
}

async function openSignIn(page) {
  const trigger = page.locator('[data-testid="signedout-signin"], [testId="signedout-signin"], button:has-text("Sign in")').first();
  await trigger.waitFor({ state: 'visible', timeout: 25000 });
  await trigger.click();
  await page.locator('[data-testid="signin"], [testId="signin"]').first().waitFor({ state: 'visible', timeout: 10000 });
}

/** Counts the signed-out boot's auth traffic during the first 4.5 s after navigation starts. */
function watchSignedOutBoot(page, windowMs = 4500) {
  const counts = { active: false, startedAt: 0, sessionGets: 0, statusReqs: 0, status401: 0 };
  const live = () => counts.active && Date.now() - counts.startedAt <= windowMs;
  page.on('request', (req) => {
    if (!live()) return;
    try {
      const u = new URL(req.url());
      if (req.method() === 'GET' && u.pathname === '/auth/session') counts.sessionGets += 1;
      if (u.pathname === '/api/compute/status') counts.statusReqs += 1;
    } catch { /* non-URL request */ }
  });
  page.on('response', (res) => {
    if (!live()) return;
    try {
      const u = new URL(res.url());
      if (u.pathname === '/api/compute/status' && res.status() === 401) counts.status401 += 1;
    } catch { /* non-URL response */ }
  });
  return {
    start() {
      counts.startedAt = Date.now();
      counts.sessionGets = 0;
      counts.statusReqs = 0;
      counts.status401 = 0;
      counts.active = true;
    },
    async finish(label) {
      const left = windowMs - (Date.now() - counts.startedAt);
      if (left > 0) await page.waitForTimeout(left);
      counts.active = false;
      console.log(`proof: ${label} signed-out boot (${windowMs} ms): GET /auth/session=${counts.sessionGets}, /api/compute/status=${counts.statusReqs} (401=${counts.status401})`);
      assert(counts.sessionGets === 1, `${label}: signed-out boot fired ${counts.sessionGets} GET /auth/session (must be === 1)`);
      assert(counts.statusReqs === 0, `${label}: signed-out boot fired ${counts.statusReqs} /api/compute/status (must be 0)`);
      assert(counts.status401 === 0, `${label}: signed-out boot fired ${counts.status401} 401 /api/compute/status (must be 0)`);
      return { sessionGets: counts.sessionGets, statusReqs: counts.statusReqs, status401: counts.status401 };
    },
  };
}

function testId(page, id) {
  return page.locator(`[data-testid="${id}"], [testId="${id}"]`).first();
}

async function main() {
  const pw = await loadPlaywright();
  const tmp = reuseDir || fs.mkdtempSync(path.join(os.tmpdir(), 'exact-web-passkey-'));
  let authProc = null;
  let mailServer = null;
  let httpsServer = null;
  const authLogs = [];
  const browserLogs = [];
  const capturedMails = [];

  try {
    const portFile = path.join(tmp, 'ports.json');
    const savedPorts = reuseDir && fs.existsSync(portFile) ? JSON.parse(fs.readFileSync(portFile, 'utf8')) : null;
    const [httpsPort, authPort, mailPort] = savedPorts
      ? [savedPorts.httpsPort, savedPorts.authPort, savedPorts.mailPort]
      : await Promise.all([freePort(), freePort(), freePort()]);
    if ((keep || reuseDir) && !savedPorts) fs.writeFileSync(portFile, JSON.stringify({ httpsPort, authPort, mailPort }));
    const origin = `https://choir.news:${httpsPort}`;
    const email = 'proof-user@example.com';

    // 1. Throwaway Ed25519 signing key (OpenSSH format, expected by auth.LoadPrivateKey), TLS cert, owners file.
    const jwtKeyPath = path.join(tmp, 'auth-signing-key');
    const tlsKeyPath = path.join(tmp, 'tls-key.pem');
    const tlsCertPath = path.join(tmp, 'tls-cert.pem');
    const ownersPath = path.join(tmp, 'owners.json');
    if (!fs.existsSync(jwtKeyPath)) {
      execFileSync('ssh-keygen', ['-q', '-t', 'ed25519', '-N', '', '-f', jwtKeyPath], { stdio: 'inherit' });
    }
    if (!fs.existsSync(tlsKeyPath) || !fs.existsSync(tlsCertPath)) {
      execFileSync('openssl', [
        'req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1',
        '-nodes', '-keyout', tlsKeyPath, '-out', tlsCertPath, '-days', '1',
        '-subj', '/CN=choir.news', '-addext', 'subjectAltName=DNS:choir.news',
      ], { stdio: 'pipe' });
    }
    fs.writeFileSync(ownersPath, JSON.stringify({ written_at: new Date().toISOString(), owners: [] }));

    // 2. Build cmd/auth to temp binary.
    const authBin = path.join(tmp, 'auth');
    if (!fs.existsSync(authBin)) {
      console.log('proof: building cmd/auth...');
      execFileSync('go', ['build', '-o', authBin, './cmd/auth'], { cwd: REPO_ROOT, stdio: 'inherit' });
    }

    // 3. Build Exact Web local site for https://choir.news:<httpsPort> (shipped grant unchanged),
    // plus a second build for https://127.0.0.1:<httpsPort> so WebKit (which lacks --host-resolver-rules)
    // is same-origin with its API_BASE_URL and exercises the web sign-in screen honestly up to the passkey call.
    const siteDir = path.join(tmp, 'site');
    const wkSiteDir = path.join(tmp, 'site-wk');
    const wkOrigin = `https://127.0.0.1:${httpsPort}`;
    if (!fs.existsSync(path.join(siteDir, 'index.html'))) {
      console.log(`proof: building Exact Web for ${origin}...`);
      execFileSync(path.join(REPO_ROOT, 'scripts/build-exact-web'), ['--local', origin, '--out', siteDir], {
        cwd: REPO_ROOT,
        env: { ...process.env, EXACT2 },
        stdio: 'inherit',
      });
    }
    if (!fs.existsSync(path.join(wkSiteDir, 'index.html'))) {
      console.log(`proof: building Exact Web (WebKit screen check) for ${wkOrigin}...`);
      execFileSync(path.join(REPO_ROOT, 'scripts/build-exact-web'), ['--local', wkOrigin, '--out', wkSiteDir], {
        cwd: REPO_ROOT,
        env: { ...process.env, EXACT2 },
        stdio: 'inherit',
      });
    }

    // 4. Local stub maild capturing the 8-digit verification code.
    mailServer = http.createServer(async (req, res) => {
      const body = await readBody(req);
      if (req.method === 'POST' && req.url === '/internal/maild/auth/signin-code') {
        const msg = JSON.parse(body.toString('utf8'));
        capturedMails.push({ to: msg.to_address, purpose: msg.purpose, code: msg.code, at: Date.now() });
        res.writeHead(200, { 'content-type': 'application/json' });
        res.end('{"ok":true}');
        return;
      }
      res.writeHead(404, { 'content-type': 'application/json' });
      res.end('{"error":"not stubbed"}');
    });
    await new Promise((r) => mailServer.listen(mailPort, '127.0.0.1', r));

    // 5. Start real cmd/auth on loopback.
    const authEnv = {
      ...process.env,
      AUTH_PORT: String(authPort),
      AUTH_DB_PATH: path.join(tmp, 'auth.db'),
      AUTH_RP_ID: 'choir.news',
      AUTH_RP_ORIGINS: origin,
      AUTH_JWT_PRIVATE_KEY_PATH: jwtKeyPath,
      AUTH_COOKIE_SECURE: 'true',
      AUTH_MAILD_URL: `http://127.0.0.1:${mailPort}`,
      AUTH_EMAIL_CODE_KEY: crypto.randomBytes(32).toString('hex'),
      AUTH_ROOM_RESERVE_GIB: '60',
      AUTH_ROOM_FOOTPRINT_GIB: '2',
      AUTH_ROOM_OWNERS_PATH: ownersPath,
    };
    authProc = spawn(authBin, [], { env: authEnv, stdio: ['ignore', 'pipe', 'pipe'] });
    authProc.stdout.on('data', (d) => authLogs.push(d.toString('utf8')));
    authProc.stderr.on('data', (d) => authLogs.push(d.toString('utf8')));
    await waitForHealth(`http://127.0.0.1:${authPort}/health`);
    console.log(`proof: cmd/auth ready on 127.0.0.1:${authPort}`);

    // 6. Same-origin HTTPS server serving Exact Web and proxying /auth/* to cmd/auth.
    const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
    let sessionDelayMs = 0;
    let finishDelayMs = 0;
    let logoutHits = 0;
    let finishHitResolve = null;
    const resolvedSite = path.resolve(siteDir);
    const resolvedWkSite = path.resolve(wkSiteDir);
    httpsServer = https.createServer({
      key: fs.readFileSync(tlsKeyPath),
      cert: fs.readFileSync(tlsCertPath),
    }, async (req, res) => {
      const host = String(req.headers.host || '');
      const activeSite = host.startsWith('127.0.0.1') ? resolvedWkSite : resolvedSite;
      const u = new URL(req.url || '/', host.startsWith('127.0.0.1') ? wkOrigin : origin);
      if (u.pathname.startsWith('/auth/')) {
        const isSession = u.pathname === '/auth/session';
        const isFinish = u.pathname === '/auth/login/finish';
        const isLogout = u.pathname === '/auth/logout';
        if (isFinish && finishHitResolve) { const r = finishHitResolve; finishHitResolve = null; r(); }
        const body = req.method === 'GET' || req.method === 'HEAD' ? undefined : await readBody(req);
        const fwdHeaders = {};
        for (const [k, v] of Object.entries(req.headers)) {
          if (v === undefined) continue;
          if (k === 'connection' || k === 'transfer-encoding') continue;
          fwdHeaders[k] = v;
        }
        fwdHeaders.host = `choir.news:${httpsPort}`;
        const proxyReq = http.request({
          hostname: '127.0.0.1',
          port: authPort,
          path: u.pathname + u.search,
          method: req.method,
          headers: fwdHeaders,
        }, (proxyRes) => {
          const outHeaders = { ...proxyRes.headers };
          const delayMs = isFinish ? finishDelayMs : isSession ? sessionDelayMs : 0;
          if (delayMs > 0 || isLogout) {
            const chunks = [];
            proxyRes.on('data', (c) => chunks.push(c));
            proxyRes.on('end', async () => {
              if (delayMs > 0) await sleep(delayMs);
              if (isLogout) logoutHits += 1;
              res.writeHead(proxyRes.statusCode || 502, outHeaders);
              res.end(Buffer.concat(chunks));
            });
            return;
          }
          res.writeHead(proxyRes.statusCode || 502, outHeaders);
          proxyRes.pipe(res);
        });
        proxyReq.on('error', (err) => {
          res.writeHead(502, { 'content-type': 'application/json' });
          res.end(JSON.stringify({ error: String(err) }));
        });
        if (body && body.length > 0) proxyReq.write(body);
        proxyReq.end();
        return;
      }
      if (u.pathname === '/api/platform/publications/front') {
        res.writeHead(200, { 'content-type': 'application/json', 'cache-control': 'no-store' });
        res.end(JSON.stringify({ stories: [], items: [] }));
        return;
      }
      if (u.pathname === '/api/compute/status') {
        const hasCookie = String(req.headers.cookie || '').includes('choir_access=');
        res.writeHead(hasCookie ? 200 : 401, { 'content-type': 'application/json', 'cache-control': 'no-store' });
        res.end(hasCookie ? JSON.stringify({ computers: [{ computer_id: 'c-proof', current: true }] }) : JSON.stringify({ error: 'unauthorized' }));
        return;
      }
      if (u.pathname.startsWith('/api/')) {
        res.writeHead(404, { 'content-type': 'application/json', 'cache-control': 'no-store' });
        res.end(JSON.stringify({ error: 'not stubbed' }));
        return;
      }
      const rel = decodeURIComponent(u.pathname).replace(/^\/+/, '');
      let target = path.resolve(activeSite, rel);
      if (target !== activeSite && !target.startsWith(activeSite + path.sep)) {
        res.writeHead(404); res.end('not found'); return;
      }
      if (target === activeSite) target = path.join(activeSite, 'index.html');
      if (!fs.existsSync(target) || !fs.statSync(target).isFile()) {
        if (path.extname(u.pathname) && !u.pathname.startsWith('/p/') && !u.pathname.startsWith('/pub/')) {
          res.writeHead(404); res.end('not found'); return;
        }
        target = path.join(activeSite, 'shell.html');
      }
      const ext = path.extname(target);
      res.writeHead(200, { 'content-type': MIME[ext] || 'application/octet-stream', 'cache-control': 'no-store' });
      fs.createReadStream(target).pipe(res);
    });
    await new Promise((r) => httpsServer.listen(httpsPort, '127.0.0.1', r));
    console.log(`proof: HTTPS server ready at ${origin} (mapped to 127.0.0.1)`);

    // 7. Chromium full WebAuthn flow with CDP virtual authenticator.
    const browser = await pw.chromium.launch({
      headless: true,
      args: [
        '--host-resolver-rules=MAP choir.news 127.0.0.1',
        '--ignore-certificate-errors',
      ],
    });
    const chromiumErrors = [];
    try {
      const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 900 } });
      const page = await context.newPage();
      page.on('pageerror', (e) => { browserLogs.push(`pageerror: ${e.message}`); chromiumErrors.push(`pageerror: ${e.message}`); });
      page.on('console', (m) => {
        const t = m.text();
        browserLogs.push(`console.${m.type()}: ${t}`);
        if (m.type() === 'error') {
          if (/status of 40[14]\b/.test(t)) return;
          chromiumErrors.push(`console.error: ${t}`);
        }
      });
      const authRequests = [];
      page.on('request', (req) => {
        if (req.url().includes('/auth/')) authRequests.push(req.url());
      });
      page.on('requestfailed', (req) => browserLogs.push(`reqfail: ${req.method()} ${req.url()} ${req.failure()?.errorText}`));
      page.on('response', (res) => {
        if (res.url().includes('/auth/')) {
          browserLogs.push(`auth: ${res.status()} ${res.request().method()} ${res.url()}`);
        }
      });
      const checkHttpOnlySessionCookies = async (label) => {
        const { cookies } = await cdp.send('Network.getAllCookies');
        for (const name of ['choir_access', 'choir_refresh']) {
          const c = cookies.find((x) => x.name === name);
          assert(c, `${label}: missing ${name} cookie`);
          assert(c.httpOnly === true, `${label}: ${name} cookie must be HttpOnly`);
          assert(c.secure === true, `${label}: ${name} cookie must be Secure`);
        }
      };
      const cdp = await context.newCDPSession(page);
      await cdp.send('WebAuthn.enable');
      const { authenticatorId } = await cdp.send('WebAuthn.addVirtualAuthenticator', {
        options: {
          protocol: 'ctap2',
          transport: 'internal',
          hasResidentKey: true,
          hasUserVerification: true,
          isUserVerified: true,
          automaticPresenceSimulation: true,
        },
      });

      const chromiumBoot = watchSignedOutBoot(page);
      chromiumBoot.start();
      await page.goto(`${origin}/`, { waitUntil: 'domcontentloaded' });
      await chromiumBoot.finish('chromium');
      await openSignIn(page);

      // Verify web UI elements: recovery link present, no reviewer password field for bare name.
      assert(await testId(page, 'signin-recover').isVisible(), 'signin-recover link missing on web');
      await testId(page, 'signup-email').fill('reviewer');
      await page.waitForTimeout(300);
      assert((await testId(page, 'name-pass').count()) === 0, 'name-pass must never appear in a browser');
      await testId(page, 'signup-email').fill(email);
      if (outDir) await page.screenshot({ path: path.join(outDir, 'chromium-signin-screen.png') });

      // Step 2: Create account (mail code -> enter code -> passkey ceremony).
      await testId(page, 'signup-create').click();
      await testId(page, 'signup-code').waitFor({ state: 'visible', timeout: 10000 });
      const mail = capturedMails.find((m) => m.to === email && /^\d{8}$/.test(String(m.code || '')));
      assert(mail, `stub maild did not capture 8-digit code for ${email}`);
      await testId(page, 'signup-code').fill(String(mail.code));
      await testId(page, 'signup-create').click();
      await waitForSession(page, true, 15000);
      // Wait for auth screen to close automatically.
      await testId(page, 'signin').waitFor({ state: 'hidden', timeout: 10000 });
      await testId(page, 'signin-waiting').waitFor({ state: 'hidden', timeout: 10000 });
      const credsAfterCreate = await cdp.send('WebAuthn.getCredentials', { authenticatorId });
      assert(credsAfterCreate.credentials.length === 1, `expected 1 credential, got ${credsAfterCreate.credentials.length}`);
      await checkNoBearerLeak(page, 'after-create');
      await checkHttpOnlySessionCookies('after-create');
      console.log('PASS chromium: create account (code + passkey ceremony, 1 credential, HttpOnly+Secure cookies, zero choir_sk_)');

      // Step 3: Reload and verify still signed in via HttpOnly cookie.
      await page.reload({ waitUntil: 'domcontentloaded' });
      await page.waitForTimeout(1500);
      const afterReload = await pageSession(page);
      assert(afterReload.body?.authenticated === true, `expected signed in after reload, got ${JSON.stringify(afterReload)}`);
      await checkNoBearerLeak(page, 'after-reload');
      if (outDir) await page.screenshot({ path: path.join(outDir, 'chromium-signedin-reloaded.png') });
      console.log('PASS chromium: reload preserves cookie session, zero choir_sk_');

      // Step 4: Sign out via UI (open Settings -> Account -> Sign out).
      const dockSettings = testId(page, 'dock-settings');
      if (await dockSettings.count() > 0 && await dockSettings.isVisible()) {
        await dockSettings.click();
      } else {
        await page.goto(`${origin}/p/settings`, { waitUntil: 'domcontentloaded' });
      }
      await testId(page, 'settings-nav-account').waitFor({ state: 'visible', timeout: 15000 });
      await testId(page, 'settings-nav-account').click();
      await testId(page, 'settings-signout').waitFor({ state: 'visible', timeout: 15000 });
      const accountNote = await testId(page, 'settings-account-note').textContent();
      assert(accountNote && accountNote.includes('browser') && accountNote.includes('cookie'), `unexpected account note: ${accountNote}`);
      await testId(page, 'settings-signout').click();
      await waitForSession(page, false, 15000);
      console.log('PASS chromium: sign out ends cookie session');

      // Step 5: Open sign-in and cancel once (disable presence simulation so sheet waits, tap Cancel).
      await openSignIn(page);
      await cdp.send('WebAuthn.setAutomaticPresenceSimulation', { authenticatorId, enabled: false });
      await testId(page, 'signup-email').fill(email);
      await testId(page, 'signin').click();
      await testId(page, 'signin-cancel').waitFor({ state: 'visible', timeout: 10000 });
      await testId(page, 'signin-cancel').click();
      await testId(page, 'signin').waitFor({ state: 'visible', timeout: 10000 });
      const afterCancel = await pageSession(page);
      assert(afterCancel.body?.authenticated === false, `cancel leaked a session: ${JSON.stringify(afterCancel)}`);
      console.log('PASS chromium: cancel leaves no session');

      // Step 5b: Cancel while /auth/login/finish is in flight with delayed /auth/session and finish replies.
      await cdp.send('WebAuthn.setAutomaticPresenceSimulation', { authenticatorId, enabled: true });
      for (const [label, sDelay, fDelay, waitMs] of [
        ['5b-1 (1.3s session, 3s finish)', 1300, 3000, 15000],
        ['5b-2 (0.6s session, 14.2s finish)', 600, 14200, 25000],
      ]) {
        const beforeLogout = logoutHits;
        const finishHit = new Promise((r) => { finishHitResolve = r; });
        sessionDelayMs = sDelay;
        finishDelayMs = fDelay;
        await testId(page, 'signup-email').fill(email);
        await testId(page, 'signin').click();
        const hit = await Promise.race([finishHit.then(() => true), sleep(15000).then(() => false)]);
        if (!hit) {
          finishHitResolve = null;
          sessionDelayMs = 0;
          finishDelayMs = 0;
        }
        assert(hit, `${label}: /auth/login/finish was not sent within 15s`);
        await testId(page, 'signin-cancel').click();
        const deadline = Date.now() + waitMs;
        while (Date.now() < deadline && logoutHits <= beforeLogout) await sleep(200);
        sessionDelayMs = 0;
        finishDelayMs = 0;
        assert(logoutHits > beforeLogout, `${label}: POST /auth/logout was not sent after slow cancel`);
        const afterSlowCancel = await pageSession(page);
        assert(afterSlowCancel.body?.authenticated === false, `${label}: slow cancel leaked a session: ${JSON.stringify(afterSlowCancel)}`);
        console.log(`PASS chromium: ${label} logged out and left no session`);
      }

      // Step 6: Sign in again with the created passkey.
      sessionDelayMs = 0;
      finishDelayMs = 0;
      await testId(page, 'signup-email').fill(email);
      await testId(page, 'signin').click();
      await waitForSession(page, true, 15000);
      await testId(page, 'signin').waitFor({ state: 'hidden', timeout: 10000 });
      await testId(page, 'signin-waiting').waitFor({ state: 'hidden', timeout: 10000 });
      await page.reload({ waitUntil: 'domcontentloaded' });
      const finalSess = await pageSession(page);
      assert(finalSess.body?.authenticated === true, `expected signed in after re-login reload, got ${JSON.stringify(finalSess)}`);
      await checkNoBearerLeak(page, 'after-relogin');
      await checkHttpOnlySessionCookies('after-relogin');
      const forbiddenAuth = authRequests.filter((u) => u.includes('/auth/app/') || u.includes('/auth/api-keys'));
      assert(forbiddenAuth.length === 0, `browser called forbidden auth route(s): ${forbiddenAuth.join(', ')}`);
      console.log('PASS chromium: sign in again + reload + HttpOnly+Secure cookies + zero /auth/app/ + zero choir_sk_');

      assert(chromiumErrors.length === 0, `chromium errors: ${chromiumErrors.join(' | ')}`);
      await cdp.send('WebAuthn.removeVirtualAuthenticator', { authenticatorId });
      await cdp.send('WebAuthn.disable');
    } finally {
      await browser.close();
    }

    // 8. WebKit check up to the passkey call (Playwright WebKit has no virtual authenticator or host-resolver-rules).
    const wk = await pw.webkit.launch({ headless: true });
    try {
      const wkCtx = await wk.newContext({ ignoreHTTPSErrors: true, viewport: { width: 390, height: 844 } });
      const wkPage = await wkCtx.newPage();
      const wkErrors = [];
      wkPage.on('pageerror', (e) => wkErrors.push(`pageerror: ${e.message}`));
      const wkBoot = watchSignedOutBoot(wkPage);
      wkBoot.start();
      await wkPage.goto(`https://127.0.0.1:${httpsPort}/`, { waitUntil: 'domcontentloaded' });
      await wkBoot.finish('webkit');
      await openSignIn(wkPage);
      assert(await testId(wkPage, 'signin-recover').isVisible(), 'webkit: signin-recover missing');
      await testId(wkPage, 'signup-email').fill('reviewer');
      await wkPage.waitForTimeout(300);
      assert((await testId(wkPage, 'name-pass').count()) === 0, 'webkit: name-pass must never appear in a browser');
      await testId(wkPage, 'signup-email').fill(email);
      if (outDir) await wkPage.screenshot({ path: path.join(outDir, 'webkit-signin-screen.png') });
      assert(wkErrors.length === 0, `webkit errors: ${wkErrors.join(' | ')}`);
      console.log('PASS webkit: sign-in form renders cleanly (email field, recovery link, no reviewer password box); Safari passkey ceremony NOT proved');
    } finally {
      await wk.close();
    }
  } catch (err) {
    if (browserLogs.length > 0) console.error('--- browser logs ---\n' + browserLogs.slice(-80).join('\n'));
    if (authLogs.length > 0) console.error('--- cmd/auth logs ---\n' + authLogs.slice(-80).join(''));
    throw err;
  } finally {
    if (httpsServer) httpsServer.close();
    if (mailServer) mailServer.close();
    if (authProc && authProc.exitCode === null) authProc.kill('SIGTERM');
    if (!keep && !reuseDir) fs.rmSync(tmp, { recursive: true, force: true });
    else console.log(`proof: kept temp dir ${tmp}`);
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
