// The browser's half of sign-in (app-signin.ts `WebSignIn`), wired to the cookie seam (api.ts) and the launch's reconcile (account.ts). Absent on a phone, which has no page.
import type { WebSignIn } from './app-signin.ts';
import { apiOrigin, forgetCredentials, openWebSignIn, resetSession, signInSessionRead, webSignInOutstanding } from './api.ts';
import { resetSettled } from './account.ts';
import { markAccountTransition } from './desktop-sync.ts';
import { inBrowser, webCookieEligible } from './origin.ts';

/** Build the browser sign-in environment. Passing `platform === 'web'` fails closed (`eligible: false`)
 * even if `window.choirWeb` failed to initialize, so a web host can never fall back to `/auth/app/*`. */
export function webSignInEnv(platform = ''): WebSignIn | undefined {
  if (!inBrowser() && platform !== 'web') return undefined;
  return {
    eligible: inBrowser() && webCookieEligible(apiOrigin()),
    origin: apiOrigin(),
    session: signInSessionRead,
    sending: openWebSignIn,
    outstanding: webSignInOutstanding,
    // As `adoptKey` does for a phone's new key: the next answer reconciles again, so another account's stored data is wiped before any source answers. A key left in this browser from before is forgotten locally (not revoked via `/auth/api-keys`, which browsers must never call): it would outrank the cookie.
    adopt: () => { markAccountTransition(); forgetCredentials(); resetSession(); resetSettled(); },
  };
}
