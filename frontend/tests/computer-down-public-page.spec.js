/**
 * The page behind the proxy's "your computer is down" notice
 * (docs/changes/2026-12-08-a-down-computer-shows-the-public-page-with-a-notice.md).
 *
 * The proxy serves the public shell with `window.__choirComputerDown = true` set
 * before the shell boots. A signed-in cookie must not make the shell boot the
 * signed-in app: it would ask the refused computer for its bootstrap and show
 * "bootstrap failed" over an empty field. It starts as the public page, calls no
 * protected route, and stays usable after the notice is dismissed.
 *
 * Mocked network, no local service stack needed beyond the dev server.
 */
import { test, expect } from '@playwright/test';

async function mockSignedInButDown(page, calls) {
  await page.route('**/auth/session', (route) => route.fulfill({
    status: 200, contentType: 'application/json',
    body: JSON.stringify({ authenticated: true, user: { id: 'u1', email: 'x@example.test' } }),
  }));
  await page.route('**/api/**', (route) => {
    const u = new URL(route.request().url());
    calls.push(u.pathname);
    if (u.pathname.startsWith('/api/platform/')) return route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
    return route.fulfill({ status: 503, contentType: 'application/json', headers: { 'retry-after': '5' },
      body: '{"error":"computer unavailable","kind":"computer_unavailable","retry_after_seconds":5}' });
  });
}

// What the public desktop itself asks for, measured: a signed-out boot (no session).
async function signedOutBootCalls(browser) {
  const page = await browser.newPage();
  const calls = [];
  await page.route('**/auth/session', (route) => route.fulfill({ status: 401, contentType: 'application/json', body: '{"authenticated":false}' }));
  await page.route('**/api/**', (route) => { calls.push(new URL(route.request().url()).pathname); return route.fulfill({ status: 401, contentType: 'application/json', body: '{}' }); });
  await page.goto('http://localhost:4173/');
  await expect(page.locator('[data-desktop]')).toBeVisible();
  await page.waitForTimeout(1500);
  await page.close();
  return new Set(calls);
}

test('with the computer-down flag the shell boots as the public page and asks for nothing a signed-out visitor would not', async ({ page, browser }) => {
  const baseline = await signedOutBootCalls(browser);
  const calls = [];
  const sessionCalls = [];
  await mockSignedInButDown(page, calls);
  page.on('request', (r) => { if (new URL(r.url()).pathname === '/auth/session') sessionCalls.push(1); });
  await page.addInitScript(() => { window.__choirComputerDown = true; });
  await page.goto('http://localhost:4173/');
  await expect(page.locator('[data-desktop]')).toBeVisible();
  await expect(page.locator('.app-root')).toHaveAttribute('data-auth-state', 'signed_out');
  await expect(page.getByText('BOOTSTRAP FAILED')).toHaveCount(0);
  await page.waitForTimeout(1500);
  // Allowlist: every call the flagged boot made is one the signed-out boot makes.
  // The session read is skipped on purpose (a valid cookie must not boot the
  // signed-in app), so /auth/session is not asked for either.
  const extra = calls.filter((p) => !baseline.has(p));
  expect(extra).toEqual([]);
  expect(sessionCalls).toEqual([]);
});

test('without the flag a signed-in cookie boots the signed-in app, as before', async ({ page }) => {
  const calls = [];
  await mockSignedInButDown(page, calls);
  await page.goto('http://localhost:4173/');
  await expect(page.locator('.app-root')).toHaveAttribute('data-auth-state', 'signed_in');
});
