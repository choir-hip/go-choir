// The browser's half of sign-in (app-signin.ts `WebSignIn`), wired to the cookie seam (api.ts) and the launch's reconcile (account.ts). Absent on a phone, which has no page.
import type { WebSignIn } from './app-signin.ts';
import { apiOrigin, forgetCredentials, openWebSignIn, resetSession, signInSessionRead, webSignInOutstanding } from './api.ts';
import { resetSettled } from './account.ts';
import { inBrowser, webCookieEligible } from './origin.ts';

export function webSignInEnv(): WebSignIn | undefined {
  if (!inBrowser()) return undefined;
  return {
    eligible: webCookieEligible(apiOrigin()),
    origin: apiOrigin(),
    session: signInSessionRead,
    sending: openWebSignIn,
    outstanding: webSignInOutstanding,
    // As `adoptKey` does for a phone's new key: the next answer reconciles again, so another account's stored data is wiped before any source answers. A key left in this browser from before is forgotten: it would outrank the cookie.
    adopt: () => { forgetCredentials(); resetSession(); resetSettled(); },
  };
}
