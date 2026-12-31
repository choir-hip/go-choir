import { accountHTTP } from './account-http.ts'
// Native iOS and Android account session backed by device secret storage
// (Apple Keychain / Android Keystore via exact:secrets) and @exact/passkeys.
// Supports signed-out listening, passkey sign-in/registration/deletion, and
// the App Review / Play Review demo account (docs/ship/demo-account.md).
import { readKeyState, readKeyId, writeKeyPair, removeKeyPair } from './secrets-host.ts'
import { withDeadline } from './timeout-host.ts'
import { CEREMONY_TIMEOUT_MS, ceremonyMessage, postPublic, refusal, sendRegisterCode } from '../AutoradioLab/passkey-ceremony.ts'

const ORIGIN = 'https://choir.news'
const APP_ID = 'news.choir.autoradio'

export type NativeAccountResult = { label?: string; state: string; owner: string; message: string }
const res = (state: string, message: string, owner = ''): NativeAccountResult => ({ state, owner, message })

type CachedSession = {
  key: string
  ownerId: string
  handle: string
  keyId: string
  computerId: string
  reviewer: boolean
  computerEntitled: boolean
}

function signedAccount(session: CachedSession): NativeAccountResult {
  return { ...res('signed', 'Signed in to Choir', session.ownerId),
    label: session.reviewer ? 'App Review account' : session.handle }
}

let cachedSession: CachedSession | undefined
let pendingAttempt: { email: string; attemptId: string; binding: string } | undefined
let pendingDeleteCancel: { token: string } | undefined

export function _resetNativeAuthForTest(): void {
  cachedSession = undefined
  pendingAttempt = undefined
  pendingDeleteCancel = undefined
}

type Whoami =
  | { state: 'signed'; handle: string; keyId: string; computerId: string; reviewer: boolean; computerEntitled: boolean }
  | { state: 'out' }
  | { state: 'unavailable' }

async function fetchWhoami(transport: typeof fetch, key: string): Promise<Whoami> {
  if (!key) return { state: 'out' }
  try {
    const r = await transport(ORIGIN + '/auth/whoami', {
      method: 'GET',
      cache: 'no-store',
      redirect: 'manual',
      headers: {
        accept: 'application/json',
        authorization: 'Bearer ' + key,
      },
      ...withDeadline(8000),
    })
    if (r.status === 401 || r.status === 403) return { state: 'out' }
    if (r.status !== 200) return { state: 'unavailable' }
    const body = await r.json()
    const handle = typeof body?.handle === 'string' ? body.handle.trim() : ''
    if (!handle) return { state: 'unavailable' }
    return {
      state: 'signed',
      handle,
      keyId: typeof body?.key_id === 'string' ? body.key_id.trim() : '',
      computerId: typeof body?.computer_id === 'string' ? body.computer_id.trim() : '',
      reviewer: body?.reviewer === true,
      computerEntitled: body?.computer_entitled !== false,
    }
  } catch {
    return { state: 'unavailable' }
  }
}

async function discoverComputerId(transport: typeof fetch, key: string): Promise<string> {
  try {
    const r = await transport(ORIGIN + '/api/compute/status', {
      method: 'GET',
      cache: 'no-store',
      redirect: 'manual',
      headers: {
        accept: 'application/json',
        authorization: 'Bearer ' + key,
      },
      ...withDeadline(8000),
    })
    if (r.status !== 200) return ''
    const body = await r.json() as {
      current_computer?: { computer_id?: string; kind?: string }
      computers?: Array<{ computer_id?: string; kind?: string; current?: boolean }>
    }
    const list = (body?.computers ?? []).filter(c => (c.kind ?? 'interactive') === 'interactive' && typeof c.computer_id === 'string' && c.computer_id)
    const pick = list.find(c => c.current === true) ?? list[0]
    if (pick?.computer_id) return pick.computer_id
    return typeof body?.current_computer?.computer_id === 'string' ? body.current_computer.computer_id : ''
  } catch {
    return ''
  }
}

async function fetchOwnerId(transport: typeof fetch, key: string, computerId: string): Promise<string> {
  if (!computerId) return ''
  try {
    const r = await transport(ORIGIN + '/api/desktop/state', {
      method: 'GET',
      cache: 'no-store',
      redirect: 'manual',
      headers: {
        accept: 'application/json',
        authorization: 'Bearer ' + key,
        'X-Choir-Computer': computerId,
      },
      ...withDeadline(8000),
    })
    if (r.status !== 200) return ''
    const body = await r.json() as { owner_id?: unknown }
    return typeof body?.owner_id === 'string' ? body.owner_id.trim() : ''
  } catch {
    return ''
  }
}

type Resolved =
  | { state: 'signed'; session: CachedSession }
  | { state: 'out' }
  | { state: 'unavailable' }

async function resolveSession(transport: typeof fetch, key: string, force = false): Promise<Resolved> {
  if (!key) {
    cachedSession = undefined
    return { state: 'out' }
  }
  if (!force && cachedSession && cachedSession.key === key && cachedSession.ownerId && (!cachedSession.computerEntitled || cachedSession.computerId)) {
    return { state: 'signed', session: cachedSession }
  }
  const w = await fetchWhoami(transport, key)
  if (w.state !== 'signed') {
    if (w.state === 'out') cachedSession = undefined
    return w
  }
  let computerId = w.computerId
  if (!computerId && w.computerEntitled) {
    computerId = await discoverComputerId(transport, key)
  }
  let ownerId = ''
  if (computerId) {
    ownerId = await fetchOwnerId(transport, key, computerId)
  }
  if (w.computerEntitled) {
    if (!computerId || !ownerId) {
      return { state: 'unavailable' }
    }
  } else if (!ownerId) {
    // Free-tier accounts have no cloud computer and therefore no desktop state;
    // keep the stable public handle as display identity.
    ownerId = w.handle
  }
  const sess: CachedSession = {
    key,
    ownerId,
    handle: w.handle,
    keyId: w.keyId,
    computerId,
    reviewer: w.reviewer,
    computerEntitled: w.computerEntitled,
  }
  cachedSession = sess
  return { state: 'signed', session: sess }
}

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'content-type': 'application/json' },
  })
}

function buildAuthHeaders(reqHeaders: HeadersInit | undefined, initHeaders: HeadersInit | undefined, key: string, computerId: string): Headers {
  const headers = new Headers(reqHeaders)
  if (initHeaders) {
    new Headers(initHeaders).forEach((v, k) => headers.set(k, v))
  }
  headers.delete('x-choir-expected-owner')
  headers.delete('authorization')
  if (key) headers.set('Authorization', 'Bearer ' + key)
  if (computerId && !headers.has('x-choir-computer')) {
    headers.set('X-Choir-Computer', computerId)
  }
  return headers
}

// Resource callers must never enter the mutation-only Exact HTTP port.
export const authFetch = (async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
  const rawUrl = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
  let parsed: URL
  try {
    parsed = new URL(rawUrl)
  } catch {
    return fetch(input, init)
  }
  if (parsed.origin !== ORIGIN) {
    return fetch(input, init)
  }

  const pathname = parsed.pathname
  const kr = await readKeyState()
  if (kr.state === 'unavailable') {
    if (pathname === '/auth/session') return jsonResponse({ authenticated: false }, 503)
    if (pathname === '/auth/accounts') return jsonResponse([], 503)
    return jsonResponse({ error: 'key store unavailable' }, 503)
  }
  const key = kr.state === 'present' ? kr.key : ''

  if (pathname === '/auth/session') {
    const r = await resolveSession(fetch, key)
    if (r.state === 'signed') {
      const s = r.session
      const label = s.reviewer ? 'App Review account' : s.handle
      return jsonResponse({ authenticated: true, user: { id: s.ownerId, email: label, reviewer: s.reviewer } }, 200)
    }
    return jsonResponse({ authenticated: false }, r.state === 'out' ? 200 : 503)
  }
  if (pathname === '/auth/accounts') {
    const r = await resolveSession(fetch, key)
    if (r.state === 'signed') {
      const s = r.session
      const label = s.reviewer ? 'App Review account' : s.handle
      return jsonResponse([{ signed_in: true, user_id: s.ownerId, email: label, active: true }], 200)
    }
    return jsonResponse([], r.state === 'out' ? 401 : 503)
  }

  let nextPath = pathname
  if (pathname === '/api/platform/takes/scoped' || pathname.startsWith('/api/platform/takes/scoped/')) {
    nextPath = '/api/platform/takes' + pathname.slice('/api/platform/takes/scoped'.length)
  } else if (pathname === '/api/platform/youtube/scoped' || pathname.startsWith('/api/platform/youtube/scoped/')) {
    nextPath = '/api/platform/youtube' + pathname.slice('/api/platform/youtube/scoped'.length)
  }

  const needsComputer = key !== '' && !nextPath.startsWith('/auth/') && nextPath !== '/api/compute/status'
  let computerId = ''
  if (needsComputer) {
    if (cachedSession && cachedSession.key === key && cachedSession.computerId) {
      computerId = cachedSession.computerId
    } else {
      const resolved = await resolveSession(fetch, key)
      if (resolved.state === 'signed') computerId = resolved.session.computerId
    }
  }

  const targetUrl = ORIGIN + nextPath + parsed.search
  const reqObj = input instanceof Request ? input : undefined
  const headers = buildAuthHeaders(reqObj?.headers, init?.headers, key, computerId)
  const nextInit: RequestInit = {
    method: init?.method ?? reqObj?.method,
    body: init?.body !== undefined ? init.body : reqObj?.body,
    signal: init?.signal ?? reqObj?.signal,
    cache: init?.cache ?? reqObj?.cache,
    redirect: init?.redirect ?? reqObj?.redirect,
    headers,
  }
  const creds = init?.credentials ?? reqObj?.credentials
  if (creds && creds !== 'include') nextInit.credentials = creds
  else if (creds === 'include') nextInit.credentials = 'omit'
  return fetch(targetUrl, nextInit)
}) as typeof fetch

function ceremonyEnv() {
  const timed = (url: RequestInfo | URL, init?: RequestInit) =>
    accountHTTP(url, { ...init, ...withDeadline(init?.method === 'POST' ? CEREMONY_TIMEOUT_MS : 8000) })
  return {
    origin: ORIGIN,
    cookies: false,
    fetch: timed as typeof fetch,
    passkeys: {
      get: async () => { throw Error('Use @exact/passkeys') },
      create: async () => { throw Error('Use @exact/passkeys') },
    },
  }
}

export async function webAccount(op: string, email: string, _owner: string): Promise<NativeAccountResult> {
  const out = res('out', 'Sign in with your Choir passkey.')

  if (op === 'cancel-code') {
    pendingAttempt = undefined
    pendingDeleteCancel = undefined
    return out
  }

  if (op === 'logout') {
    const kr = await readKeyState()
    if (kr.state === 'unavailable') {
      return res('unavailable', 'Unlock this device to sign out.')
    }
    if (kr.state === 'absent') {
      cachedSession = undefined
      pendingAttempt = undefined
      pendingDeleteCancel = undefined
      return res('out', 'Signed out.')
    }
    const key = kr.key
    let keyId = await readKeyId()
    if (!keyId) {
      const w = await fetchWhoami(accountHTTP, key)
      if (w.state === 'signed') keyId = w.keyId
      else if (w.state === 'out') {
        try {
          await removeKeyPair()
        } catch {
          return res('unavailable', 'Could not clear the saved key from this device. Try Sign out again.')
        }
        cachedSession = undefined
        pendingAttempt = undefined
        pendingDeleteCancel = undefined
        return res('out', 'Signed out.')
      } else {
        return res('signed', 'Could not reach Choir to revoke this device key. Check your connection and try Sign out again.', _owner)
      }
    }
    if (!keyId) {
      return res('signed', 'Could not identify this device key to revoke it. Try Sign out again.', _owner)
    }
    try {
      const r = await accountHTTP(ORIGIN + '/auth/api-keys/' + encodeURIComponent(keyId), {
        method: 'DELETE',
        cache: 'no-store',
        redirect: 'manual',
        headers: { authorization: 'Bearer ' + key },
        ...withDeadline(8000),
      })
      if (!(r.status === 401 || r.status === 404 || (r.status >= 200 && r.status < 300))) {
        return res('signed', 'Could not revoke this device key on Choir. Try Sign out again.', _owner)
      }
    } catch {
      return res('signed', 'Could not reach Choir to revoke this device key. Check your connection and try Sign out again.', _owner)
    }
    try {
      await removeKeyPair()
    } catch {
      return res('unavailable', 'Revoked on Choir, but could not clear the saved key from this device. Try Sign out again.')
    }
    cachedSession = undefined
    pendingAttempt = undefined
    pendingDeleteCancel = undefined
    return res('out', 'Signed out.')
  }

  if (op === 'cancel') {
    const offer = pendingDeleteCancel
    if (!offer) return out
    try {
      const reply = await postPublic(ceremonyEnv(), '/auth/account/delete/cancel', {
        cancel_token: offer.token,
        app: APP_ID,
      })
      if (reply.status === 409) {
        pendingDeleteCancel = undefined
        return res('out', 'Removal has begun and cannot be cancelled.')
      }
      if (reply.status === 400) {
        pendingDeleteCancel = undefined
        return res('out', 'The offer expired. Sign in again to check this account.')
      }
      const body = reply.body as { api_key?: unknown; key_id?: unknown } | null
      const apiKey = typeof body?.api_key === 'string' ? body.api_key : ''
      const keyId = typeof body?.key_id === 'string' ? body.key_id : ''
      if (reply.status === 200 && apiKey.startsWith('choir_sk_') && keyId) {
        await writeKeyPair(apiKey, keyId)
        pendingDeleteCancel = undefined
        cachedSession = undefined
        const resolved = await resolveSession(accountHTTP, apiKey, true)
        if (resolved.state === 'signed') return signedAccount(resolved.session)
        return res('unavailable', 'Deletion cancelled, but could not reach Choir. Tap Check again.')
      }
      return res('deleting', 'Choir could not confirm cancellation. Try again.')
    } catch {
      return res('deleting', 'Choir could not confirm cancellation. Check your connection and try again.')
    }
  }

  if (op === 'mail' || op === 'recover') {
    const address = email.trim()
    if (!/^[^@\s]+@[^@\s]+$/.test(address)) return res('out', 'Enter your email address.')
    try {
      const env = ceremonyEnv()
      if (op === 'recover') {
        const reply = await postPublic(env, '/auth/recovery/request', { email: address })
        if (reply.status < 200 || reply.status >= 300) throw refusal(reply)
        return res('out', 'If this address has an account, check your email for a recovery link.')
      }
      const binding = Array.from(crypto.getRandomValues(new Uint8Array(32)), b => b.toString(16).padStart(2, '0')).join('')
      const attemptId = await sendRegisterCode(env, address, binding)
      pendingAttempt = { email: address, attemptId, binding }
      return res('code', 'Enter the eight-digit code we emailed you. Existing accounts receive a recovery link instead.')
    } catch (e) {
      return res('out', ceremonyMessage(e, 'create', false))
    }
  }

  if (op === 'check' && pendingAttempt) {
    return res('code', 'Enter the eight-digit code sent to ' + pendingAttempt.email + '.')
  }

  const kr = await readKeyState()
  if (kr.state === 'unavailable') {
    return res('unavailable', 'Could not read your saved session. Unlock this device and tap Check again.')
  }
  if (kr.state === 'absent') {
    cachedSession = undefined
    return out
  }
  const resolved = await resolveSession(accountHTTP, kr.key, op === 'check')
  if (resolved.state === 'signed') return signedAccount(resolved.session)
  if (resolved.state === 'out') {
    // Resource reads cannot mutate exact:secrets (LLP 1172.009.000 D3);
    // the next sign-in or logout send overwrites or removes the expired key.
    return res('out', 'Your session expired. Sign in again.')
  }
  return res('unavailable', 'Could not reach Choir. Check your connection and try again.')
}

export async function nativePasskeyBegin(mode: string, code: string, _nonce: number): Promise<{ ok: boolean; options: string; message: string }> {
  try {
    const env = ceremonyEnv()
    if (mode === 'login') {
      const reply = await postPublic(env, '/auth/app/login/begin', {})
      const pk = (reply.body as { publicKey?: Record<string, unknown> } | null)?.publicKey
      if (reply.status !== 200 || !pk || typeof pk !== 'object') {
        return { ok: false, options: '', message: reply.status === 200 ? 'Could not prepare passkey sign-in.' : ceremonyMessage(refusal(reply), 'signin', false) }
      }
      const clean = { ...pk }
      delete clean.extensions
      return { ok: true, options: JSON.stringify(clean), message: '' }
    }
    if (mode === 'register') {
      const held = pendingAttempt
      const trimmed = code.trim()
      if (!held) return { ok: false, options: '', message: 'Ask for a fresh email code first.' }
      if (!/^\d{8}$/.test(trimmed)) return { ok: false, options: '', message: 'Enter the eight-digit code from your email.' }
      const reply = await postPublic(env, '/auth/register/begin', {
        email: held.email,
        attempt_id: held.attemptId,
        code: trimmed,
        binding: held.binding,
      })
      const pk = (reply.body as { publicKey?: Record<string, unknown> } | null)?.publicKey
      if (reply.status !== 200 || !pk || typeof pk !== 'object') {
        return { ok: false, options: '', message: ceremonyMessage(refusal(reply), 'create', false) }
      }
      // Code is now spent on the server; clear pendingAttempt so a later check cannot resurrect it.
      pendingAttempt = undefined
      const clean = { ...pk }
      delete clean.extensions
      return { ok: true, options: JSON.stringify(clean), message: '' }
    }
    if (mode === 'delete') {
      const kr = await readKeyState()
      if (kr.state !== 'present') {
        return { ok: false, options: '', message: 'Sign in again before deleting this account.' }
      }
      const w = await fetchWhoami(accountHTTP, kr.key)
      if (w.state === 'signed' && w.reviewer) {
        return { ok: false, options: '', message: 'This review account cannot be deleted from the app.' }
      }
      const r = await accountHTTP(ORIGIN + '/auth/account/delete/begin', {
        method: 'POST',
        cache: 'no-store',
        redirect: 'manual',
        headers: {
          'content-type': 'application/json',
          accept: 'application/json',
          authorization: 'Bearer ' + kr.key,
        },
        body: '{}',
        ...withDeadline(CEREMONY_TIMEOUT_MS),
      })
      let parsedBody: unknown = null
      try { parsedBody = JSON.parse(await r.text()) } catch { /* status suffices */ }
      if (r.status === 403) {
        const err = (parsedBody as { error?: unknown } | null)?.error
        return {
          ok: false,
          options: '',
          message: typeof err === 'string' && err ? err : 'This account cannot be deleted from the app.',
        }
      }
      const pk = (parsedBody as { publicKey?: Record<string, unknown> } | null)?.publicKey
      if (r.status !== 200 || !pk || typeof pk !== 'object') {
        return { ok: false, options: '', message: 'Could not start account deletion. Try again.' }
      }
      const clean = { ...pk }
      delete clean.extensions
      return { ok: true, options: JSON.stringify(clean), message: '' }
    }
    return { ok: false, options: '', message: '' }
  } catch (e) {
    return { ok: false, options: '', message: ceremonyMessage(e, mode === 'register' ? 'create' : 'signin', false) }
  }
}

export async function nativePasskeyFinish(mode: string, credentialJson: string): Promise<NativeAccountResult> {
  if (!credentialJson) return res('out', 'Passkey confirmation was cancelled.')
  let credential: unknown
  try {
    credential = JSON.parse(credentialJson)
  } catch {
    return res('out', 'Could not read the passkey response.')
  }

  if (mode === 'delete') {
    const kr = await readKeyState()
    if (kr.state !== 'present') return res('out', 'Sign in again to check this account.')
    const { id, rawId, type, response } = (credential ?? {}) as Record<string, unknown>
    if (!id || !rawId || type !== 'public-key' || !response) {
      return res('unavailable', 'Could not read the passkey confirmation. No deletion was submitted.')
    }
    try {
      const r = await accountHTTP(ORIGIN + '/auth/account/delete/finish', {
        method: 'POST',
        cache: 'no-store',
        redirect: 'manual',
        headers: {
          'content-type': 'application/json',
          accept: 'application/json',
          authorization: 'Bearer ' + kr.key,
        },
        body: JSON.stringify({ id, rawId, type, response }),
        ...withDeadline(CEREMONY_TIMEOUT_MS),
      })
      let receipt: { ok?: unknown; job_id?: unknown; purge_after?: unknown } | null = null
      try { receipt = JSON.parse(await r.text()) } catch { /* status suffices */ }
      if (r.status !== 200 || receipt?.ok !== true || typeof receipt.job_id !== 'string' || !receipt.job_id || typeof receipt.purge_after !== 'string' || !Number.isFinite(Date.parse(receipt.purge_after))) {
        return res('unavailable', 'Could not confirm account deletion. Check your account status before trying again.')
      }
      cachedSession = undefined
      pendingAttempt = undefined
      pendingDeleteCancel = undefined
      try { await removeKeyPair() } catch { /* server has revoked all keys for this user */ }
      const when = new Date(receipt.purge_after).toISOString().slice(0, 16).replace('T', ' ')
      return res('out', 'Deletion scheduled. Removal starts no earlier than ' + when + ' UTC. Sign in with your passkey before removal begins to cancel.')
    } catch {
      return res('unavailable', 'Could not confirm account deletion. Check your connection and tap Check again.')
    }
  }

  const path = mode === 'register' ? '/auth/app/register/finish' : '/auth/app/login/finish'
  try {
    const reply = await postPublic(ceremonyEnv(), path, { app: APP_ID, credential })
    const body = reply.body as Record<string, unknown> | null
    if (reply.status === 403 && body?.error === 'account_deletion_pending' && typeof body.cancel_token === 'string' && body.cancel_token) {
      pendingDeleteCancel = { token: body.cancel_token }
      return res('deleting', 'This account is scheduled for deletion. Choose Cancel deletion and sign in to keep it.')
    }
    if (reply.status === 403 && body?.error === 'account_deletion_purging') {
      return res('out', 'Removal has begun and cannot be cancelled.')
    }
    if (reply.status !== 200) {
      return res('out', ceremonyMessage(refusal(reply), mode === 'register' ? 'create' : 'signin', false))
    }
    const apiKey = typeof body?.api_key === 'string' ? body.api_key : ''
    const keyId = typeof body?.key_id === 'string' ? body.key_id : ''
    if (!apiKey.startsWith('choir_sk_') || !keyId) {
      return res('out', 'Could not complete sign-in. Try again.')
    }
    await writeKeyPair(apiKey, keyId)
    cachedSession = undefined
    pendingAttempt = undefined
    pendingDeleteCancel = undefined
    const resolved = await resolveSession(accountHTTP, apiKey, true)
    if (resolved.state === 'signed') return signedAccount(resolved.session)
    return res('unavailable', 'Signed in, but could not reach Choir. Tap Check again.')
  } catch (e) {
    return res('out', ceremonyMessage(e, mode === 'register' ? 'create' : 'signin', false))
  }
}

export async function nativeReviewerLogin(username: string, password: string): Promise<NativeAccountResult> {
  const user = username.trim()
  if (user !== 'reviewer' || !password) return res('out', 'Enter your user name and password.')
  try {
    const reply = await postPublic(ceremonyEnv(), '/auth/app/demo/login', {
      app: APP_ID,
      username: user,
      password,
    })
    const body = reply.body as Record<string, unknown> | null
    if (reply.status === 429) return res('out', 'Too many sign-in attempts. Try again in a few minutes.')
    if (reply.status !== 200) return res('out', 'Check the user name and password.')
    const apiKey = typeof body?.api_key === 'string' ? body.api_key : ''
    const keyId = typeof body?.key_id === 'string' ? body.key_id : ''
    if (!apiKey.startsWith('choir_sk_') || !keyId) return res('out', 'Could not complete sign-in.')
    await writeKeyPair(apiKey, keyId)
    cachedSession = undefined
    pendingAttempt = undefined
    pendingDeleteCancel = undefined
    const resolved = await resolveSession(accountHTTP, apiKey, true)
    if (resolved.state === 'signed') return signedAccount(resolved.session)
    return res('unavailable', 'Signed in, but could not reach Choir. Tap Check again.')
  } catch {
    return res('out', 'Could not reach Choir. Check your connection and try again.')
  }
}

export function browserOrigin() { return ORIGIN }
export function selectedPassage() { return '' }
