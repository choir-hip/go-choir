import { afterEach, beforeEach, expect, test } from 'bun:test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import {
  _resetNativeAuthForTest,
  authFetch,
  nativePasskeyBegin,
  nativePasskeyFinish,
  nativeReviewerLogin,
  webAccount,
} from './account-host.ts'
import { _setTestSecretFault, readKey, readKeyId, removeKeyPair, writeKeyPair } from './secrets-host.ts'

const origFetch = globalThis.fetch

beforeEach(async () => {
  _setTestSecretFault(null)
  _resetNativeAuthForTest()
  await removeKeyPair()
})

afterEach(async () => {
  globalThis.fetch = origFetch
  _setTestSecretFault(null)
  _resetNativeAuthForTest()
  await removeKeyPair()
})

test('signed-out authFetch handles query strings, leaves third-party URLs untouched, and surfaces locked keystore', async () => {
  const seen: Array<{ url: string; auth: string | null }> = []
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    const h = new Headers(init?.headers)
    seen.push({ url, auth: h.get('authorization') })
    return new Response(JSON.stringify({ ok: true }), { status: 200 })
  }) as typeof fetch

  const sess = await authFetch('https://choir.news/auth/session?ts=123')
  expect(sess.status).toBe(200)
  expect(await sess.json()).toEqual({ authenticated: false })

  const accts = await authFetch('https://choir.news/auth/accounts?from=settings')
  expect(accts.status).toBe(401)
  expect(await accts.json()).toEqual([])

  await authFetch('https://example.org/feed.xml', { headers: { Authorization: 'Bearer other' } })
  await authFetch('https://choir.news.evil.com/auth/session', { headers: { Authorization: 'Bearer third' } })
  expect(seen).toEqual([
    { url: 'https://example.org/feed.xml', auth: 'Bearer other' },
    { url: 'https://choir.news.evil.com/auth/session', auth: 'Bearer third' },
  ])

  // Locked Keychain / Keystore must report unavailable (503), never silently signed-out.
  _setTestSecretFault('read')
  const lockedSess = await authFetch('https://choir.news/auth/session')
  expect(lockedSess.status).toBe(503)
  const lockedCheck = await webAccount('check', '', '')
  expect(lockedCheck.state).toBe('unavailable')
})

test('nativeReviewerLogin resolves real owner_id + computer_id, attaches X-Choir-Computer to UGC/scoped routes, preserves query strings, and refuses reviewer deletion', async () => {
  const calls: Array<{
    url: string
    method: string
    auth: string | null
    computer: string | null
    expectedOwner: string | null
    credentials?: RequestCredentials
    body?: string
  }> = []
  let revokeStatus = 500
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    const h = new Headers(init?.headers)
    calls.push({
      url,
      method: init?.method ?? 'GET',
      auth: h.get('authorization'),
      computer: h.get('x-choir-computer'),
      expectedOwner: h.get('x-choir-expected-owner'),
      credentials: init?.credentials,
      body: typeof init?.body === 'string' ? init.body : undefined,
    })
    if (url === 'https://choir.news/auth/app/demo/login') {
      return new Response(JSON.stringify({ api_key: 'choir_sk_test_reviewer_key_1234', key_id: 'kid-rev-1' }), { status: 200 })
    }
    if (url === 'https://choir.news/auth/whoami') {
      return new Response(JSON.stringify({
        handle: 'writer-rev001',
        key_id: 'kid-rev-1',
        computer_id: '',
        reviewer: true,
        computer_entitled: true,
      }), { status: 200 })
    }
    if (url === 'https://choir.news/api/compute/status') {
      return new Response(JSON.stringify({
        computers: [{ computer_id: 'cmp-reviewer-1', kind: 'interactive', current: true }],
      }), { status: 200 })
    }
    if (url === 'https://choir.news/api/desktop/state') {
      expect(h.get('x-choir-computer')).toBe('cmp-reviewer-1')
      return new Response(JSON.stringify({ owner_id: 'usr_real_reviewer_42', desktop_id: 'primary', windows: [] }), { status: 200 })
    }
    if (url === 'https://choir.news/auth/api-keys/kid-rev-1' && init?.method === 'DELETE') {
      return new Response('', { status: revokeStatus })
    }
    return new Response(JSON.stringify({ ok: true }), { status: 200 })
  }) as typeof fetch

  for (const prefix of ['y', 'review', 'reviewer@example.test', 'reviewers']) {
    expect((await nativeReviewerLogin(prefix, 'unused')).state).toBe('out')
  }
  const empty = await nativeReviewerLogin('reviewer', '')
  expect(empty.state).toBe('out')
  expect(calls).toHaveLength(0)

  const signed = await nativeReviewerLogin('reviewer', 'secret-pass')
  expect(signed).toEqual({ state: 'signed', owner: 'usr_real_reviewer_42', label: 'App Review account', message: 'Signed in to Choir' })
  expect(await readKey()).toBe('choir_sk_test_reviewer_key_1234')
  expect(await readKeyId()).toBe('kid-rev-1')

  const sess = await authFetch('https://choir.news/auth/session')
  expect(await sess.json()).toEqual({
    authenticated: true,
    user: { id: 'usr_real_reviewer_42', email: 'App Review account', reviewer: true },
  })

  // Reviewer account must be refused in-app deletion.
  const delBegin = await nativePasskeyBegin('delete', '', 0)
  expect(delBegin.ok).toBe(false)
  expect(delBegin.message).toContain('review account')

  // Scoped Takes base path with query string AND sub-path report both get rewritten + X-Choir-Computer.
  await authFetch('https://choir.news/api/platform/takes/scoped?limit=20&mine=1', {
    method: 'GET',
    credentials: 'include',
    headers: { 'X-Choir-Expected-Owner': 'usr_real_reviewer_42' },
  })
  await authFetch('https://choir.news/api/platform/takes/scoped/tk-1/report', {
    method: 'POST',
    credentials: 'include',
    headers: { 'X-Choir-Expected-Owner': 'usr_real_reviewer_42', 'content-type': 'application/json' },
    body: '{"reason":"spam"}',
  })
  await authFetch('https://choir.news/api/platform/youtube/scoped?limit=5', {
    method: 'GET',
    credentials: 'include',
    headers: { 'X-Choir-Expected-Owner': 'usr_real_reviewer_42' },
  })

  const takesList = calls.find(c => c.url === 'https://choir.news/api/platform/takes?limit=20&mine=1')
  expect(takesList?.auth).toBe('Bearer choir_sk_test_reviewer_key_1234')
  expect(takesList?.computer).toBe('cmp-reviewer-1')
  expect(takesList?.expectedOwner).toBeNull()
  expect(takesList?.credentials).toBe('omit')

  const reportCall = calls.find(c => c.url === 'https://choir.news/api/platform/takes/tk-1/report')
  expect(reportCall?.auth).toBe('Bearer choir_sk_test_reviewer_key_1234')
  expect(reportCall?.computer).toBe('cmp-reviewer-1')
  expect(reportCall?.expectedOwner).toBeNull()

  const ytCall = calls.find(c => c.url === 'https://choir.news/api/platform/youtube?limit=5')
  expect(ytCall?.auth).toBe('Bearer choir_sk_test_reviewer_key_1234')
  expect(ytCall?.computer).toBe('cmp-reviewer-1')

  // Logout MUST keep local key when server revoke returns 500!
  const failedLogout = await webAccount('logout', '', 'usr_real_reviewer_42')
  expect(failedLogout.state).toBe('signed')
  expect(await readKey()).toBe('choir_sk_test_reviewer_key_1234')

  // Logout MUST surface unavailable if local key removal throws even after server revoke!
  revokeStatus = 200
  _setTestSecretFault('remove')
  const removeFailLogout = await webAccount('logout', '', 'usr_real_reviewer_42')
  expect(removeFailLogout.state).toBe('unavailable')
  expect(await readKey()).toBe('choir_sk_test_reviewer_key_1234')

  // Clean logout succeeds when both server revoke and local removal succeed.
  _setTestSecretFault(null)
  const out = await webAccount('logout', '', 'usr_real_reviewer_42')
  expect(out.state).toBe('out')
  expect(await readKey()).toBe('')
  expect(await readKeyId()).toBe('')
})

test('passkey registration validates 8 digits before spending code, and native in-app deletion schedules purge and clears local key', async () => {
  let registerBeginCalls = 0
  let deleteFinishCalls = 0
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    if (url === 'https://choir.news/auth/register/mail') {
      return new Response(JSON.stringify({ attempt_id: 'att-1' }), { status: 200 })
    }
    if (url === 'https://choir.news/auth/register/begin') {
      registerBeginCalls++
      return new Response(JSON.stringify({
        publicKey: { challenge: 'reg-chal', rp: { id: 'choir.news' }, extensions: { prf: {} } },
      }), { status: 200 })
    }
    if (url === 'https://choir.news/auth/app/register/finish') {
      return new Response(JSON.stringify({ api_key: 'choir_sk_user_key_777', key_id: 'kid-u-7' }), { status: 200 })
    }
    if (url === 'https://choir.news/auth/whoami') {
      return new Response(JSON.stringify({
        handle: 'writer-abc123',
        key_id: 'kid-u-7',
        computer_id: 'cmp-u-7',
        reviewer: false,
        computer_entitled: true,
      }), { status: 200 })
    }
    if (url === 'https://choir.news/api/desktop/state') {
      return new Response(JSON.stringify({ owner_id: 'usr_alice_7', desktop_id: 'primary', windows: [] }), { status: 200 })
    }
    if (url === 'https://choir.news/auth/account/delete/begin') {
      expect(new Headers(init?.headers).get('authorization')).toBe('Bearer choir_sk_user_key_777')
      return new Response(JSON.stringify({
        publicKey: { challenge: 'del-chal', rpId: 'choir.news', extensions: { credProps: true } },
      }), { status: 200 })
    }
    if (url === 'https://choir.news/auth/account/delete/finish') {
      deleteFinishCalls++
      expect(new Headers(init?.headers).get('authorization')).toBe('Bearer choir_sk_user_key_777')
      return new Response(JSON.stringify({
        ok: true,
        job_id: 'del-job-1',
        purge_after: '2027-01-02T12:00:00Z',
      }), { status: 200 })
    }
    return new Response('', { status: 404 })
  }) as typeof fetch

  const mailed = await webAccount('mail', 'alice@example.org', '')
  expect(mailed.state).toBe('code')

  // Non-digit 8-char code must fail locally without hitting /auth/register/begin.
  const badCode = await nativePasskeyBegin('register', '1234abcd', 0)
  expect(badCode.ok).toBe(false)
  expect(badCode.message).toContain('eight-digit')
  expect(registerBeginCalls).toBe(0)

  // Valid 8-digit code spends the attempt and clears pendingAttempt.
  const regBegin = await nativePasskeyBegin('register', '12345678', 0)
  expect(regBegin.ok).toBe(true)
  expect(JSON.parse(regBegin.options)).toEqual({ challenge: 'reg-chal', rp: { id: 'choir.news' } })
  expect(registerBeginCalls).toBe(1)

  // A subsequent check does NOT resurrect stale code state after code was spent.
  const afterSpendCheck = await webAccount('check', '', '')
  expect(afterSpendCheck.state).toBe('out')

  const created = await nativePasskeyFinish('register', JSON.stringify({ id: 'cred-reg' }))
  expect(created).toEqual({ state: 'signed', owner: 'usr_alice_7', label: 'writer-abc123', message: 'Signed in to Choir' })

  // In-app passkey-confirmed account deletion (Google Play requirement).
  const delBegin = await nativePasskeyBegin('delete', '', 0)
  expect(delBegin.ok).toBe(true)
  expect(JSON.parse(delBegin.options)).toEqual({ challenge: 'del-chal', rpId: 'choir.news' })

  const delDone = await nativePasskeyFinish('delete', JSON.stringify({
    id: 'cred-reg',
    rawId: 'cred-reg',
    type: 'public-key',
    response: { authenticatorData: 'x', clientDataJSON: 'y', signature: 'z' },
  }))
  expect(deleteFinishCalls).toBe(1)
  expect(delDone.state).toBe('out')
  expect(delDone.message).toContain('2027-01-02 12:00 UTC')
  expect(await readKey()).toBe('')
})

test('pending deletion cancel preserves offer across transient server error and restores key on 200', async () => {
  let cancelAttempt = 0
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    if (url === 'https://choir.news/auth/app/login/finish') {
      return new Response(JSON.stringify({ error: 'account_deletion_pending', cancel_token: 'tok-cancel-1' }), { status: 403 })
    }
    if (url === 'https://choir.news/auth/account/delete/cancel') {
      cancelAttempt++
      if (cancelAttempt === 1) return new Response('', { status: 503 })
      return new Response(JSON.stringify({ api_key: 'choir_sk_restored_key_9999', key_id: 'kid-restored-1' }), { status: 200 })
    }
    if (url === 'https://choir.news/auth/whoami') {
      const auth = new Headers(init?.headers).get('authorization')
      if (auth === 'Bearer choir_sk_expired') return new Response('', { status: 401 })
      return new Response(JSON.stringify({
        handle: 'writer-free01',
        key_id: 'kid-restored-1',
        computer_id: '',
        reviewer: false,
        computer_entitled: false,
      }), { status: 200 })
    }
    return new Response('', { status: 404 })
  }) as typeof fetch

  const del = await nativePasskeyFinish('login', JSON.stringify({ id: 'cred-1' }))
  expect(del.state).toBe('deleting')

  // First attempt fails with 503: offer MUST stay alive for retry.
  const transient = await webAccount('cancel', '', '')
  expect(transient.state).toBe('deleting')

  // Second attempt succeeds (free-tier user with no cloud computer keeps handle as owner).
  const restored = await webAccount('cancel', '', '')
  expect(restored).toEqual({ state: 'signed', owner: 'writer-free01', label: 'writer-free01', message: 'Signed in to Choir' })
  expect(await readKey()).toBe('choir_sk_restored_key_9999')

  // Read-only check on expired key reports out without mutating exact:secrets.
  await writeKeyPair('choir_sk_expired', 'kid-old')
  const checked = await webAccount('check', '', '')
  expect(checked.state).toBe('out')
  expect(await readKey()).toBe('choir_sk_expired')
})

test('entitled account with pending/missing computer discovery returns unavailable instead of handle fallback', async () => {
  await writeKeyPair('choir_sk_entitled_pending', 'kid-pend')
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    if (url === 'https://choir.news/auth/whoami') {
      return new Response(JSON.stringify({
        handle: 'writer-pend01',
        key_id: 'kid-pend',
        computer_id: '',
        reviewer: false,
        computer_entitled: true,
      }), { status: 200 })
    }
    if (url === 'https://choir.news/api/compute/status') {
      return new Response(JSON.stringify({ status: 'not_started', computers: [] }), { status: 200 })
    }
    return new Response('', { status: 500 })
  }) as typeof fetch

  const check = await webAccount('check', '', '')
  expect(check.state).toBe('unavailable')
  expect(check.owner).toBe('')

  const sess = await authFetch('https://choir.news/auth/session')
  expect(sess.status).toBe(503)
  expect(await sess.json()).toEqual({ authenticated: false })
})

test('stage-app.sh stages exact:secrets and passkeys grants for ios/android while keeping web clean', () => {
  const temp = mkdtempSync(join(tmpdir(), 'exact3-w7-stage-'))
  const env = { ...process.env, MESM_RESOURCES: join(temp, 'no-mesm') }
  try {
    for (const plat of ['ios', 'android'] as const) {
      const dir = join(temp, plat)
      execFileSync('bash', [join(import.meta.dir, 'stage-app.sh'), dir, plat, '--sources-only'], { env })
      expect(readFileSync(join(dir, 'secrets-host.ts'), 'utf8')).toContain("from 'exact:secrets'")
      const appTs = readFileSync(join(dir, 'app.ts'), 'utf8')
      expect(appTs).toContain('secret.keep choir.key')
      expect(appTs).toContain('secret.keep choir.key-id')
      const manifest = JSON.parse(readFileSync(join(dir, 'app.json'), 'utf8'))
      expect(readFileSync(join(dir, 'app.ts'), 'utf8')).toContain('net.fetch https://choir.news')
      const ui = readFileSync(join(dir, 'app.contract'), 'utf8')
      expect(ui).toContain('addressInput.trim() == "reviewer"')
      expect(ui).toContain('send nativeLoginOpts = passkeyBegin')
      expect(ui).toContain('tag="account-address-field"')
      expect(readFileSync(join(dir,'account-http.ts'),'utf8')).toContain("from 'exact:http'")
      expect(manifest.packages).toContain('@exact/passkeys')
      expect(manifest.grants).toContain('passkeys')
      expect(manifest.config['@exact/passkeys']['passkeys.rpId']).toBe('choir.news')
    }
    const webDir = join(temp, 'web')
    execFileSync('bash', [join(import.meta.dir, 'stage-app.sh'), webDir, 'web'], { env })
    expect(readFileSync(join(webDir, 'secrets-host.ts'), 'utf8')).not.toContain("from 'exact:secrets'")
    expect(readFileSync(join(webDir, 'app.ts'), 'utf8')).not.toContain('secret.keep choir.key')
  } finally {
    rmSync(temp, { recursive: true, force: true })
  }
}, 20_000)
