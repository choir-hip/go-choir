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

test('with the computer-down flag the shell boots as the public page and calls no protected route', async ({ page }) => {
  const calls = [];
  await mockSignedInButDown(page, calls);
  await page.addInitScript(() => { window.__choirComputerDown = true; });
  await page.goto('http://localhost:4173/');
  await expect(page.locator('[data-desktop]')).toBeVisible();
  await expect(page.locator('.app-root')).toHaveAttribute('data-auth-state', 'signed_out');
  await expect(page.getByText('BOOTSTRAP FAILED')).toHaveCount(0);
  expect(calls.filter((p) => p.startsWith('/api/shell/') || p === '/api/ws')).toEqual([]);
});

test('without the flag a signed-in cookie boots the signed-in app, as before', async ({ page }) => {
  const calls = [];
  await mockSignedInButDown(page, calls);
  await page.goto('http://localhost:4173/');
  await expect(page.locator('.app-root')).toHaveAttribute('data-auth-state', 'signed_in');
});
