// The passkey ceremony, in one small module: the server's options in, the platform's passkey screen (Exact's `@exact/passkeys`), the credential out.
// It is shared: sign-in and account creation (app-signin.ts) use it, and account deletion will use `getCeremony` for a fresh assertion (no caller yet). It holds no key and
// makes no key: the credential it returns goes to a finish route the caller names, and the caller keeps what that route answers.
//
// `create` is the web's own register/begin (an email and the mailed code, then creation options); `get` is a discoverable assertion with no email
// (`/auth/app/login/begin`, internal/auth/app_ceremony.go). The relying party is choir.news, the same one the web site uses, so a passkey made here
// signs in at choir.news and the reverse. A grant `auth.passkey choir.news` and the Associated Domains entitlement (the build derives it) let
// the platform accept the app for that site.
//
// Plain errors, each one a `kind` the screen words (`ceremonyMessage`): the person cancelled, there is no passkey for this site on this phone,
// the passkey exists already, sign-up is closed (the server's waitlist answer), the phone is offline. Nothing here logs a challenge or a credential.

export type CeremonyKind = 'nobody' | 'cancelled' | 'exists' | 'closed' | 'offline' | 'unsupported' | 'busy' | 'refused' | 'email' | 'code' | 'unproved' | 'failed';

export class CeremonyError extends Error {
  kind: CeremonyKind;
  constructor(kind: CeremonyKind, message = '') { super(message || kind); this.name = 'CeremonyError'; this.kind = kind; }
}

/** `credentials` of `@exact/passkeys`, as far as this file uses it. `publicKey` is the options' inner object, as the server sends it. */
export type Passkeys = {
  create(options: { publicKey: unknown }): Promise<unknown>;
  get(options: { publicKey: unknown }): Promise<unknown>;
};

/** `cookies`: the browser's sign-in (app-signin.ts `web`): every call carries the server's HttpOnly cookies and follows no redirect. A phone never says it. */
export type CeremonyEnv = { origin: string; passkeys: Passkeys; fetch?: typeof fetch; cookies?: boolean };

/** A deadline, not a limit. */
export const CEREMONY_TIMEOUT_MS = 15000;
export const LOGIN_BEGIN_PATH = '/auth/app/login/begin';
export const REGISTER_BEGIN_PATH = '/auth/register/begin';
export const REGISTER_MAIL_PATH = '/auth/register/mail';

/** What proves the address before an account is made: the mailed code, the attempt it belongs to, and the secret this client made when it asked (a code works only for the client that asked). */
export type Proof = { attemptId: string; code: string; binding: string };

export type Reply = { status: number; body: unknown };

/** POST JSON to the server's public route. Throws CeremonyError('offline') when no answer came. */
export async function postPublic(env: CeremonyEnv, path: string, body: unknown): Promise<Reply> {
  const doFetch = env.fetch ?? fetch;
  let response: Response;
  try {
    response = await doFetch(env.origin + path, {
      method: 'POST', headers: { 'content-type': 'application/json', accept: 'application/json' },
      body: JSON.stringify(body), exactTimeout: CEREMONY_TIMEOUT_MS, ...(env.cookies ? { credentials: 'include', redirect: 'manual' } : {}),
    } as RequestInit);
  } catch { throw new CeremonyError('offline'); }
  let parsed: unknown = null;
  try { parsed = JSON.parse(await response.text()); } catch { /* the status says enough */ }
  return { status: response.status, body: parsed };
}

type KnownField = 'code' | 'error' | 'name' | 'publicKey' | 'attempt_id';
type CeremonyBody = { code?: unknown; error?: unknown; name?: unknown; publicKey?: unknown; attempt_id?: unknown };
const field = (o: unknown, name: KnownField): unknown => {
  if (!o || typeof o !== 'object') return undefined;
  const obj = o as CeremonyBody;
  switch (name) {
    case 'code': return obj.code;
    case 'error': return obj.error;
    case 'name': return obj.name;
    case 'publicKey': return obj.publicKey;
    case 'attempt_id': return obj.attempt_id;
  }
};

/** A refusal from the server's begin or finish route, as a CeremonyError. The server's own `error` string is kept only for the cases where it is the person's to read. */
export function refusal(reply: Reply): CeremonyError {
  const code = field(reply.body, 'code'), text = String(field(reply.body, 'error') ?? '').slice(0, 200);
  if (reply.status === 403 && code === 'registration_waitlist') return new CeremonyError('closed', text);
  if (reply.status === 403 && code === 'address_unproved') return new CeremonyError('unproved', text);
  if (reply.status === 400 && (code === 'proof_required' || /invalid or expired code/i.test(text))) return new CeremonyError('code', text);
  if (reply.status === 409) return new CeremonyError('exists', text);
  if (reply.status === 404 && /user not found|no registered passkeys/i.test(text)) return new CeremonyError('nobody', text);      // the web's sign-in by address
  if (reply.status === 429) return new CeremonyError('busy', text);
  if (reply.status === 400 && /valid email|email is required/i.test(text)) return new CeremonyError('email', text);
  if (reply.status === 503) return new CeremonyError('busy', text);
  return new CeremonyError('failed', `the server answered ${reply.status}`);
}

/** What the platform's rejection is: Exact answers WebAuthn's DOMException names (`name`, and Apple's `code`). */
export function platformError(e: unknown): CeremonyError {
  const name = String(field(e, 'name') ?? field(e, 'code') ?? '');
  if (name === 'NotAllowedError' || name === 'AbortError') return new CeremonyError('cancelled');
  if (name === 'InvalidStateError') return new CeremonyError('exists');
  if (name === 'NotSupportedError') return new CeremonyError('unsupported');
  if (name === 'SecurityError') return new CeremonyError('refused');
  return new CeremonyError('failed', name || 'the passkey screen failed');
}

function publicKeyOf(body: unknown): unknown {
  const pk = field(body, 'publicKey');
  if (!pk || typeof pk !== 'object') throw new CeremonyError('failed', 'the server sent no passkey options');
  return pk;
}

/** Ask the server to mail a code to `email`. No account exists afterwards; an address that has one is mailed its recovery link instead, and the answer is the same. Answers the attempt's id. */
export async function sendRegisterCode(env: CeremonyEnv, email: string, binding: string): Promise<string> {
  const reply = await postPublic(env, REGISTER_MAIL_PATH, { email, binding });
  if (reply.status !== 200) throw refusal(reply);
  const id = field(reply.body, 'attempt_id');
  if (typeof id !== 'string' || id === '') throw new CeremonyError('failed', 'the server sent no attempt');
  return id;
}

/** Create a passkey for `email`, whose address `proof` proves: the server's creation options, the platform's screen. Answers the credential the finish route takes. */
export async function createCeremony(env: CeremonyEnv, email: string, proof: Proof): Promise<unknown> {
  const begin = await postPublic(env, REGISTER_BEGIN_PATH, { email, attempt_id: proof.attemptId, code: proof.code, binding: proof.binding });
  if (begin.status !== 200) throw refusal(begin);
  const publicKey = publicKeyOf(begin.body);
  try { return await env.passkeys.create({ publicKey }); } catch (e) { throw platformError(e); }
}

/** Sign in with a passkey the phone holds for this site; no email is typed (a discoverable credential). `beginPath` is the route that makes the options (a deletion's fresh assertion names its own). */
export async function getCeremony(env: CeremonyEnv, beginPath: string = LOGIN_BEGIN_PATH, beginBody: unknown = {}): Promise<unknown> {
  const begin = await postPublic(env, beginPath, beginBody);
  if (begin.status !== 200) throw refusal(begin);
  const publicKey = publicKeyOf(begin.body);
  try { return await env.passkeys.get({ publicKey }); } catch (e) { throw platformError(e); }
}

/** The words for a failure, plain and short. `mode`: what the person was doing. A cancel on sign-in also covers "no passkey for choir.news on this phone": the platform answers the two alike. */
export function ceremonyMessage(e: unknown, mode: 'create' | 'signin', web = false): string {
  const kind: CeremonyKind = e instanceof CeremonyError ? e.kind : 'failed';
  if (web) {
    // A browser is not "this phone", and its recovery page is a link on the same screen.
    switch (kind) {
      case 'cancelled': return mode === 'create' ? 'No passkey was made.' : 'No passkey was used. If you have none for Choir here, create an account or recover one below.';
      case 'exists': return mode === 'create' ? 'You already have this passkey, or the email already has an account (we mailed it a recovery link). Sign in instead.' : 'No passkey here works for this account. Recover the account by email.';
      case 'unsupported': return 'This browser cannot use passkeys.';
      case 'refused': return 'This page could not be verified for choir.news. Try again later.';
      case 'unproved': return "This account's email address has not been verified. Recover the account by email, then sign in.";
      case 'nobody': return 'No passkey is on file for that address. Create an account first, or recover the account by email.';
    }
  }
  switch (kind) {
    case 'cancelled': return mode === 'create' ? 'No passkey was made.' : 'No passkey was used. If this phone has none for Choir, create an account first.';
    case 'exists': return mode === 'create' ? 'This phone already has this passkey, or the email already has an account (we mailed it a recovery link). Sign in instead.' : 'This phone has no passkey that works here. Create an account first.';
    case 'closed': return 'Choir is full for now. You are on the waiting list, and we will email you when there is room.';
    case 'offline': return 'No connection. Check the network and try again.';
    case 'unsupported': return 'This phone cannot make passkeys here. Check that iCloud Keychain is on.';
    case 'refused': return 'The app could not be verified for choir.news. Try again later.';
    case 'busy': return 'Choir is busy. Try again in a moment.';
    case 'email': return 'Enter a valid email address.';
    case 'code': return 'That code did not work. Check the code in the email, or ask for a new one.';
    case 'unproved': return "This account's email address has not been verified. Recover the account by email at choir.news, then sign in.";
    default: return 'Something went wrong. Try again.';
  }
}
