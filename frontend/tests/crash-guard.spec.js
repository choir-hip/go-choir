/**
 * Crash guard: a window that was opening when the page died comes back held
 * and is not mounted; Reopen mounts it, Close removes it; a normal reload
 * after the quiet period restores it normally
 * (docs/problems/desktop-restore-reopens-the-window-that-crashed-the-page-crash-loop-2026-11-16.md).
 * Mocked backend; run against `vite preview` on :4173. "Died while pending"
 * is simulated by blocking the leaving handlers and reloading (dieAndReload),
 * which is exactly what a page death leaves behind.
 */
import { test, expect } from '@playwright/test';

const WINDOWS = [
  { window_id: 'w-settings', app_id: 'settings', title: 'Settings', geometry: { x: 60, y: 40, width: 640, height: 480 }, mode: 'normal', z_index: 5, app_context: { windowTitle: 'Settings' } },
];
const KEY = 'choir.crashGuard.v1:user-1';

let stateStatus = 200;
let stateWindows = WINDOWS;

async function mock(context) {
  await context.route('**/auth/**', (route) => {
    const p = new URL(route.request().url()).pathname;
    const body = p === '/auth/session'
      ? { authenticated: true, user: { id: 'user-1', user_id: 'user-1', email: 'x@example.com', display_name: 'X' } }
      : {};
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
  });
  await context.route('**/api/**', (route) => {
    const req = route.request();
    const p = new URL(req.url()).pathname;
    const json = (b, s = 200) => route.fulfill({ status: s, contentType: 'application/json', body: JSON.stringify(b) });
    if (p === '/api/desktop/state') {
      if (req.method() === 'GET' && stateStatus !== 200) return json({ error: 'down' }, stateStatus);
      if (req.method() === 'GET') return json({ owner_id: 'user-1', windows: stateWindows, active_window_id: 'w-settings', icon_positions: {} });
      return json({ ok: true, updated_at: new Date().toISOString() });
    }
    if (p === '/api/preferences/theme') return json({ theme: { schema_version: 2, id: 'aero-chrome-heart' } });
    if (p === '/api/media/recents') return json({ items: [] });
    if (p === '/api/shell/bootstrap') return json({ ok: true, computer_id: 'computer-demo' });
    return json({ error: 'not mocked' }, 404);
  });
}

async function open(browser) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await mock(context);
  await context.addInitScript(DYING_INIT);
  const page = await context.newPage();
  const live = { ws: null };
  await page.routeWebSocket(/\/api\/ws/, (ws) => { live.ws = ws; ws.send(JSON.stringify({ type: 'connected' })); });
  return { context, page, live };
}

async function ready(page) {
  await page.goto('/', { waitUntil: 'domcontentloaded' });
  await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
}

// A page that dies runs no handlers. An init script registers, before the app,
// listeners that swallow pagehide and visibilitychange once window.__dying is
// set; dieAndReload sets it and reloads: what a hung or killed page leaves
// behind, and what a leaving page does not.
const DYING_INIT = () => {
  const stop = (e) => { if (window.__dying) e.stopImmediatePropagation(); };
  window.addEventListener('pagehide', stop, true);
  document.addEventListener('visibilitychange', stop, true);
};

async function dieAndReload(page) {
  await page.evaluate(() => { window.__dying = true; });
  await page.reload({ waitUntil: 'domcontentloaded' });
}

// Ctrl+K opens the desk; its overview button opens the window overview.
async function openOverview(page) {
  await page.keyboard.press('Control+k');
  await page.locator('[data-desk-overview]').click();
}

const pendingFor = (page) =>
  page.evaluate((key) => {
    // Entries are keyed window|page; answer by window id.
    const pending = JSON.parse(localStorage.getItem(key) || '{}').pending || {};
    return Object.fromEntries(Object.values(pending).map((e) => [e.windowId, e]));
  }, KEY);

test('a window pending at the last death is held, reopened, and closed', async ({ browser }) => {
  const { context, page } = await open(browser);
  await ready(page);
  const window = page.locator('[data-window][data-window-id="w-settings"]');
  await expect(window).toBeVisible();
  // Mounting wrote the pending marker before the body existed.
  await expect.poll(() => pendingFor(page)).toHaveProperty('w-settings');

  // The page "dies": nothing clears the marker; the tab is reloaded.
  await dieAndReload(page);
  await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
  const held = page.locator('[data-window][data-window-id="w-settings"] [data-crash-held]');
  await expect(held).toBeVisible();
  await expect(held).toContainText('was still opening when the page was reloaded or stopped');
  await expect(page.locator('[data-window][data-window-id="w-settings"] [data-suspended-app]')).toHaveCount(0);
  expect(await pendingFor(page)).toEqual({});

  // Reopen mounts the body and writes the marker again.
  await held.locator('[data-crash-held-reopen]').click();
  await expect(held).toHaveCount(0);
  await expect.poll(() => pendingFor(page)).toHaveProperty('w-settings');

  // A second death: held again, now with the count and Close first.
  await dieAndReload(page);
  await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
  await expect(held).toHaveAttribute('data-crash-held-count', '2');
  await expect(held.locator('button').first()).toHaveAttribute('data-crash-held-close', '');

  // Close removes the window and the guard's memory of it.
  await held.locator('[data-crash-held-close]').click();
  await expect(page.locator('[data-window][data-window-id="w-settings"]')).toHaveCount(0);
  expect(await pendingFor(page)).toEqual({});
  await context.close();
});

test('a reload after the quiet period restores the window normally', async ({ browser }) => {
  const { context, page } = await open(browser);
  await ready(page);
  await expect(page.locator('[data-window][data-window-id="w-settings"]')).toBeVisible();
  // The marker was written first (an inert guard would pass the next line alone)...
  expect(Object.keys(await pendingFor(page))).not.toEqual([]);
  // ...and is proven away after about 8 s of the page being alive and visible.
  await expect.poll(() => pendingFor(page), { timeout: 20000 }).toEqual({});
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
  await expect(page.locator('[data-window][data-window-id="w-settings"]')).toBeVisible();
  await expect(page.locator('[data-crash-held]')).toHaveCount(0);
  await context.close();
});

test('a pending marker from a tab that is gone holds the window in a brand-new tab', async ({ browser }) => {
  // The first context leaves a pending marker and is abandoned without a clean exit.
  const first = await open(browser);
  await ready(first.page);
  await expect.poll(() => pendingFor(first.page)).toHaveProperty('w-settings');
  const stored = await first.page.evaluate((key) => localStorage.getItem(key), KEY);
  await first.context.close();

  // A second context has new sessionStorage (a new tab id) and, here, its own localStorage seeded
  // with what the dead tab left behind.
  const second = await open(browser);
  await second.context.addInitScript(([key, value]) => {
    if (!localStorage.getItem(key)) localStorage.setItem(key, value);
  }, [KEY, stored]);
  await ready(second.page);
  const held = second.page.locator('[data-window][data-window-id="w-settings"] [data-crash-held]');
  await expect(held).toBeVisible();
  await second.context.close();
});

test('storage entirely unavailable: the desktop works as before, nothing held', async ({ browser }) => {
  const { context, page } = await open(browser);
  await context.addInitScript(() => {
    const boom = () => { throw new Error('storage blocked'); };
    for (const name of ['localStorage', 'sessionStorage']) {
      Object.defineProperty(window, name, { configurable: true, get: boom });
    }
  });
  const errors = [];
  page.on('pageerror', (err) => errors.push(String(err)));
  await ready(page);
  await expect(page.locator('[data-window][data-window-id="w-settings"]')).toBeVisible();
  await expect(page.locator('[data-crash-held]')).toHaveCount(0);
  expect(errors.filter((e) => /crash|storage blocked/i.test(e))).toEqual([]);
  await context.close();
});

test('the pending marker exists in storage before the app body root exists', async ({ browser }) => {
  const { context, page } = await open(browser);
  await context.addInitScript((key) => {
    window.__order = { markerAtBodyRoot: null };
    const check = () => {
      if (window.__order.markerAtBodyRoot !== null) return;
      if (!document.querySelector('[data-app-host][data-app-window-id="w-settings"]')) return;
      window.__order.markerAtBodyRoot = Object.keys(JSON.parse(localStorage.getItem(key) || '{}').pending || {});
    };
    new MutationObserver(check).observe(document, { childList: true, subtree: true });
  }, KEY);
  await ready(page);
  await expect(page.locator('[data-app-host][data-app-window-id="w-settings"]')).toBeAttached();
  const seen = await page.evaluate(() => window.__order.markerAtBodyRoot);
  expect(seen).not.toBeNull();
  expect(seen.some((k) => k.startsWith('w-settings|'))).toBe(true);
  await context.close();
});

test('a reload inside the quiet period (account switched in another tab) is not a crash', async ({ browser }) => {
  const { context, page } = await open(browser);
  await ready(page);
  expect(Object.keys(await pendingFor(page))).not.toEqual([]);
  // Still inside the quiet period: the page leaves alive, so its markers go with it.
  await Promise.all([
    page.waitForEvent('framenavigated'),
    page.evaluate(() => new BroadcastChannel('choir-accounts').postMessage({ type: 'account-switched', from: 'another-tab', user_id: 'user-1' })),
  ]);
  await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
  await expect(page.locator('[data-window][data-window-id="w-settings"]')).toBeVisible();
  await expect(page.locator('[data-crash-held]')).toHaveCount(0);
  await context.close();
});

test('a failed desktop-state fetch does not leave an unguarded desktop', async ({ browser }) => {
  stateStatus = 500;
  try {
    const { context, page } = await open(browser);
    await ready(page);
    await page.locator('[data-desktop-icon-id="settings"]').click();
    const body = page.locator('[data-app-host][data-app-id="settings"]');
    await expect(body).toBeAttached();
    const keys = Object.keys(await pendingFor(page));
    expect(keys.length).toBe(1);
    await context.close();
  } finally {
    stateStatus = 200;
  }
});

test('a route opened at load is held when the previous boot died, with a failed state fetch', async ({ browser }) => {
  stateStatus = 500;
  try {
    const { context, page } = await open(browser);
    await page.goto('/pub/texture/a-story', { waitUntil: 'domcontentloaded' });
    await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
    // First load: the route's window opened and its body mounted, marker written.
    await expect(page.locator('[data-window][data-window-app-id="texture"]')).toBeVisible();
    await expect(page.locator('[data-app-host][data-app-id="texture"]')).toBeAttached();
    expect(Object.keys(await pendingFor(page)).length).toBe(1);

    // The page dies; the reload opens the same route with a fresh window id.
    await dieAndReload(page);
    await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
    const held = page.locator('[data-window][data-window-app-id="texture"] [data-crash-held]');
    await expect(held).toBeVisible();
    await expect(page.locator('[data-app-host][data-app-id="texture"]')).toHaveCount(0);
    // Durable by app and route: the next load holds it again, with a fresh window id.
    await page.reload({ waitUntil: 'domcontentloaded' });
    await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
    await expect(held).toBeVisible();
    await expect(page.locator('[data-app-host][data-app-id="texture"]')).toHaveCount(0);
    await context.close();
  } finally {
    stateStatus = 200;
  }
});

test('a hold is durable: held stays held across further reloads, and Reopen then an immediate reload is held again', async ({ browser }) => {
  const { context, page } = await open(browser);
  await ready(page);
  await expect.poll(() => pendingFor(page)).toHaveProperty('w-settings');
  const held = page.locator('[data-window][data-window-id="w-settings"] [data-crash-held]');
  const reload = async (dies = false) => {
    if (dies) await dieAndReload(page);
    else await page.reload({ waitUntil: 'domcontentloaded' });
    await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
  };
  await reload(true);
  await expect(held).toBeVisible();
  // Nothing is mounted while held, so there is no marker: only the durable hold keeps it so.
  await reload();
  await expect(held).toBeVisible();
  await reload();
  await expect(held).toBeVisible();
  await expect(held).toHaveAttribute('data-crash-held-count', '1');
  await expect(page.locator('[data-app-host][data-app-window-id="w-settings"]')).toHaveCount(0);

  // Reopen, then an immediate reload (no quiet period): held again, count up.
  await held.locator('[data-crash-held-reopen]').click();
  await expect(page.locator('[data-app-host][data-app-window-id="w-settings"]')).toBeAttached();
  await reload(true);
  await expect(held).toHaveAttribute('data-crash-held-count', '2');
  await context.close();
});

test('a navigator.locks.query that never resolves does not hold the desktop on the boot screen', async ({ browser }) => {
  const { context, page } = await open(browser);
  await context.addInitScript(() => {
    Object.defineProperty(navigator.locks, 'query', { configurable: true, value: () => new Promise(() => {}) });
  });
  const started = Date.now();
  await ready(page);
  await expect(page.locator('[data-window][data-window-id="w-settings"]')).toBeVisible();
  expect(Date.now() - started).toBeLessThan(15000);
  await context.close();
});

test('a failed first fetch, then a remote update delivering a held window: held', async ({ browser }) => {
  const { context, page, live } = await open(browser);
  await ready(page);
  await expect.poll(() => pendingFor(page)).toHaveProperty('w-settings');
  stateStatus = 500;
  try {
    await dieAndReload(page);
    await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
    await expect(page.locator('[data-window][data-window-id="w-settings"]')).toHaveCount(0);
    stateStatus = 200;
    await expect.poll(() => live.ws !== null).toBe(true);
    live.ws.send(JSON.stringify({
      type: 'event',
      kind: 'desktop.window_placement.updated',
      stream_seq: 1,
      payload: { source_session_id: 'another-session' },
    }));
    const held = page.locator('[data-window][data-window-id="w-settings"] [data-crash-held]');
    await expect(held).toBeVisible();
    await expect(page.locator('[data-app-host][data-app-window-id="w-settings"]')).toHaveCount(0);
  } finally {
    stateStatus = 200;
  }
  await context.close();
});

test('Reopen, then suspend, then reload: still held', async ({ browser }) => {
  stateWindows = [
    { ...WINDOWS[0] },
    { window_id: 'w-audio', app_id: 'audio', title: 'Audio', geometry: { x: 760, y: 40, width: 600, height: 400 }, mode: 'normal', z_index: 3, app_context: { windowTitle: 'Audio' } },
  ];
  try {
    const { context, page } = await open(browser);
    await ready(page);
    await expect(page.locator('[data-app-host][data-app-window-id="w-audio"]')).toBeAttached();
    await dieAndReload(page);
    await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
    const heldAudio = page.locator('[data-window][data-window-id="w-audio"] [data-crash-held]');
    await expect(heldAudio).toBeVisible();
    await heldAudio.locator('[data-crash-held-reopen]').click();
    await expect(page.locator('[data-app-host][data-app-window-id="w-audio"]')).toBeAttached();

    // Raise the settings window through the overview, then park the (heavy) audio window.
    await openOverview(page);
    await page.locator('[data-overview-card-window-id="w-settings"] [data-overview-card-focus]').click();
    await openOverview(page);
    await page.locator('[data-overview-card-window-id="w-audio"] [data-overview-card-suspend]').click();
    await expect(page.locator('[data-window][data-window-id="w-audio"] [data-suspended-app]')).toBeVisible();
    await expect(page.locator('[data-app-host][data-app-window-id="w-audio"]')).toHaveCount(0);

    await page.reload({ waitUntil: 'domcontentloaded' });
    await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
    await expect(heldAudio).toBeVisible();
    await expect(page.locator('[data-app-host][data-app-window-id="w-audio"]')).toHaveCount(0);
    await context.close();
  } finally {
    stateWindows = WINDOWS;
  }
});

test('closing a second tab inside the quiet period does not hold a healthy tab', async ({ browser }) => {
  const { context, page } = await open(browser);
  await ready(page);
  // Tab A is healthy: every marker proven.
  await expect.poll(() => pendingFor(page), { timeout: 20000 }).toEqual({});
  // Tab B opens the same desktop and is closed a second later, before its quiet period.
  const second = await context.newPage();
  await second.routeWebSocket(/\/api\/ws/, (ws) => ws.send(JSON.stringify({ type: 'connected' })));
  await second.goto('/', { waitUntil: 'domcontentloaded' });
  await second.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
  await expect.poll(() => pendingFor(second)).toHaveProperty('w-settings');
  await second.waitForTimeout(1000);
  await second.close();
  // Tab A reloads: nothing is held.
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
  await expect(page.locator('[data-window][data-window-id="w-settings"]')).toBeVisible();
  await expect(page.locator('[data-crash-held]')).toHaveCount(0);
  await context.close();
});

test('a held automatic open also holds a restored window that matches it', async ({ browser }) => {
  const routed = { window_id: 'w-route', app_id: 'texture', title: 'Texture', geometry: { x: 60, y: 40, width: 640, height: 480 }, mode: 'normal', z_index: 5, app_context: { windowTitle: 'Texture', publishedRoutePath: '/pub/texture/a-story', allowMultiple: true } };
  stateWindows = [];
  stateStatus = 500;
  try {
    const { context, page } = await open(browser);
    await page.goto('/pub/texture/a-story', { waitUntil: 'domcontentloaded' });
    await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
    await expect(page.locator('[data-app-host][data-app-id="texture"]')).toBeAttached();
    // The route's window dies the page (fresh window id, never saved); then the
    // server does have a matching window, restored by id route and app.
    await dieAndReload(page);
    await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
    await expect(page.locator('[data-window][data-window-app-id="texture"] [data-crash-held]')).toBeVisible();
    stateStatus = 200;
    stateWindows = [routed];
    await page.reload({ waitUntil: 'domcontentloaded' });
    await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
    await expect(page.locator('[data-window][data-window-id="w-route"] [data-crash-held]')).toBeVisible();
    await expect(page.locator('[data-app-host][data-app-id="texture"]')).toHaveCount(0);
    await context.close();
  } finally {
    stateStatus = 200;
    stateWindows = WINDOWS;
  }
});

// ---------------------------------------------------------------------------
// Legacy layout exit/switch/live-sync E2E coverage (RED on b20e6d7921; these
// tests describe the target behavior from the structural reassessment).
// Each test owns its routes/context and releases any held request in finally
// so a red run fails quickly and never hangs CI.
// ---------------------------------------------------------------------------

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

async function openMock(browser, { handleAuth, handleApi } = {}) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  try {
    const json = (route, body, status = 200) => route.fulfill({
      status,
      contentType: 'application/json',
      body: JSON.stringify(body),
    });
    await context.route('**/auth/**', async (route) => {
      const req = route.request();
      const p = new URL(req.url()).pathname;
      if (handleAuth) {
        const handled = await handleAuth(req, p, (body, status) => json(route, body, status), route);
        if (handled) return;
      }
      if (p === '/auth/session') return json(route, { authenticated: true, user: { id: 'user-1', user_id: 'user-1', email: 'x@example.com', display_name: 'X' } });
      if (p === '/auth/accounts') return json(route, []);
      if (p === '/auth/logout') return json(route, {});
      return json(route, {});
    });
    await context.route('**/api/**', async (route) => {
      const req = route.request();
      const p = new URL(req.url()).pathname;
      if (handleApi) {
        const handled = await handleApi(req, p, (body, status) => json(route, body, status), route);
        if (handled) return;
      }
      if (p === '/api/preferences/theme') return json(route, { theme: { schema_version: 2, id: 'aero-chrome-heart' } });
      if (p === '/api/media/recents') return json(route, { items: [] });
      if (p === '/api/shell/bootstrap') return json(route, { ok: true, computer_id: 'computer-demo' });
      return json(route, { error: 'not mocked' }, 404);
    });
    const page = await context.newPage();
    const live = { ws: null };
    await page.routeWebSocket(/\/api\/ws/, (ws) => { live.ws = ws; ws.send(JSON.stringify({ type: 'connected' })); });
    return { context, page, live };
  } catch (err) {
    await context.close();
    throw err;
  }
}

async function readyMock(page) {
  await page.goto('/', { waitUntil: 'domcontentloaded' });
  await page.locator('[data-desktop-ready="true"]').first().waitFor({ timeout: 30000 });
}

test('legacy exit choice renders above the open launcher; Stay keeps session; confirmed discard signs out', async ({ browser }) => {
  let signedIn = true;
  const revision = 'sha256:' + 'a'.repeat(64);
  let putCalls = 0;
  const handleAuth = async (req, p, json) => {
    if (p === '/auth/session') {
      await json(signedIn
        ? { authenticated: true, user: { id: 'user-1', user_id: 'user-1', email: 'x@example.com', display_name: 'X' } }
        : { authenticated: false });
      return true;
    }
    if (p === '/auth/accounts') {
      await json([
        { user_id: 'user-1', email: 'x@example.com', active: signedIn, signed_in: signedIn },
        { user_id: 'user-2', email: 'y@example.com', active: false, signed_in: true },
      ]);
      return true;
    }
    if (p === '/auth/accounts/signout') {
      signedIn = false;
      await json({ authenticated: false });
      return true;
    }
    if (p === '/auth/logout') {
      signedIn = false;
      await json({});
      return true;
    }
    return false;
  };
  const handleApi = async (req, p, json) => {
    if (p !== '/api/desktop/state') return false;
    if (req.method() === 'GET') {
      await json({ owner_id: 'user-1', windows: WINDOWS, active_window_id: 'w-settings', icon_positions: {}, revision });
      return true;
    }
    putCalls += 1;
    await json({ error: 'desktop state changed' }, 409);
    return true;
  };
  const { context, page } = await openMock(browser, { handleAuth, handleApi });
  try {
    await readyMock(page);
    // Open a window from the launcher so the layout becomes dirty and the PUT conflicts (409).
    await page.locator('[data-desk-menu-button]').click();
    await expect(page.locator('[data-desk-sheet]')).toBeVisible();
    const firstApp = page.locator('[data-desk-sheet-app]').first();
    await expect(firstApp).toBeVisible();
    await firstApp.click();
    await expect(page.locator('[data-desktop-layout-notice][data-desktop-layout-notice-kind="conflict"]')).toBeVisible({ timeout: 10000 });
    expect(putCalls).toBeGreaterThan(0);

    // Reopen the launcher (z-index 9999) and trigger the deliberate active-account sign-out action
    // while blocked dirty; the launcher stays open, so the exit choice must render above it.
    await page.locator('[data-desk-menu-button]').click();
    await expect(page.locator('[data-desk-sheet]')).toBeVisible();
    await expect(page.locator('[data-desk-accounts]')).toBeVisible();
    await page.locator('[data-desk-account][data-active="true"] [data-desk-account-signout]').click();
    const choice = page.locator('[data-desktop-layout-choice]');
    const stay = page.locator('[data-desktop-layout-choice] [data-desktop-layout-stay]');
    await expect(choice).toBeVisible();
    await expect(page.locator('[data-desk-sheet]')).toBeVisible();
    const top = await page.evaluate(() => {
      const button = document.querySelector('[data-desktop-layout-choice] [data-desktop-layout-stay]');
      const panel = button && button.closest('[data-desktop-layout-choice]');
      const backdrop = button && button.closest('[data-modal-backdrop]');
      if (!button || !panel || !backdrop) return { inside: false, z: '', modal: false };
      const rect = button.getBoundingClientRect();
      const hit = document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2);
      return {
        inside: Boolean(hit && hit.closest('[data-desktop-layout-choice]')),
        z: getComputedStyle(backdrop).zIndex,
        modal: Boolean(button.closest('[data-modal][role="dialog"][aria-modal="true"]')),
      };
    });
    expect(top.modal).toBe(true);
    expect(Number(top.z)).toBeGreaterThan(9999);
    expect(top.inside).toBe(true);

    await stay.click();
    await expect(choice).toHaveCount(0);
    await expect(page.locator('[data-desktop][data-authenticated="true"]')).toBeVisible();
    await expect(page.locator('[data-desktop-layout-notice][data-desktop-layout-notice-kind="conflict"]')).toBeVisible();

    // Invoke again and confirm discard: the account sign-out proceeds and reloads signed out.
    await page.locator('[data-desk-account][data-active="true"] [data-desk-account-signout]').click();
    await expect(choice).toBeVisible();
    await page.locator('[data-desktop-layout-choice] [data-desktop-layout-confirm-switch]').click();
    await expect(page.locator('.app-root')).toHaveAttribute('data-auth-state', 'signed_out', { timeout: 10000 });
    await expect(page.locator('[data-desktop][data-authenticated="true"]')).toHaveCount(0);
  } finally {
    await context.close();
  }
});

test('failed deliberate account switch cancels the fence and keeps edits made during preparation', async ({ browser }) => {
  let revision = 'sha256:' + 'b'.repeat(64);
  let puts = 0;
  const putBodies = [];
  const switchStarted = deferred();
  const releaseSwitch = deferred();
  const switchHandled = deferred();
  const handleAuth = async (req, p, json) => {
    if (p === '/auth/session') {
      await json({ authenticated: true, user: { id: 'user-1', user_id: 'user-1', email: 'x@example.com', display_name: 'X' } });
      return true;
    }
    if (p === '/auth/accounts') {
      await json([
        { user_id: 'user-1', email: 'x@example.com', active: true, signed_in: true },
        { user_id: 'user-2', email: 'y@example.com', active: false, signed_in: true },
      ]);
      return true;
    }
    if (p === '/auth/accounts/switch') {
      switchStarted.resolve();
      try {
        await releaseSwitch.promise;
        await json({ error: 'that account is signed out', reason: 'member_signed_out' }, 403);
      } catch (_err) {
        // Request/context closed during a red run.
      }
      switchHandled.resolve();
      return true;
    }
    return false;
  };
  const handleApi = async (req, p, json) => {
    if (p !== '/api/desktop/state') return false;
    if (req.method() === 'GET') {
      await json({ owner_id: 'user-1', windows: [], active_window_id: '', icon_positions: {}, revision });
      return true;
    }
    const body = JSON.parse(req.postData() || '{}');
    putBodies.push(body);
    if (body.expected_revision !== revision) {
      await json({ error: 'desktop state changed' }, 409);
      return true;
    }
    puts += 1;
    revision = 'sha256:' + String(puts).padStart(64, 'c');
    await json({ revision });
    return true;
  };
  const { context, page } = await openMock(browser, { handleAuth, handleApi });
  try {
    await readyMock(page);
    await page.locator('[data-desk-menu-button]').click();
    await expect(page.locator('[data-desk-accounts]')).toBeVisible();
    await page.locator('[data-desk-account][data-active="false"] [data-desk-account-switch]').click();
    await switchStarted.promise;
    // Close the launcher while the switch POST is pending; the reversible fence is active.
    await page.keyboard.press('Escape');
    await expect(page.locator('[data-desk-sheet]')).toHaveCount(0);
    // Layout edit made during the switch fence: open a window from the desktop icon.
    await page.locator('[data-desktop-icon-id="settings"]').click();
    await expect(page.locator('[data-window]')).toHaveCount(1, { timeout: 5000 });
    releaseSwitch.resolve();
    await switchHandled.promise;
    // The edit must not be silently lost: the cancelled fence reconciles a conditional PUT.
    await expect.poll(() => putBodies.length, { timeout: 5000 }).toBeGreaterThan(0);
    await expect(page.locator('[data-window]')).toHaveCount(1);
    expect(putBodies[putBodies.length - 1].windows.length).toBeGreaterThan(0);
  } finally {
    releaseSwitch.resolve();
    switchHandled.resolve();
    await Promise.resolve();
    await context.close();
  }
});

test('forced expiry during bounded logout wait cancels the deadline and offers no stale exit choice', async ({ browser }) => {
  let sessionAuth = true;
  let logoutCalls = 0;
  const revision = 'sha256:' + 'd'.repeat(64);
  const putStarted = deferred();
  const releasePut = deferred();
  const handleAuth = async (req, p, json) => {
    if (p === '/auth/session') {
      await json(sessionAuth
        ? { authenticated: true, user: { id: 'user-1', user_id: 'user-1', email: 'x@example.com', display_name: 'X' } }
        : { authenticated: false });
      return true;
    }
    if (p === '/auth/accounts') {
      await json([]);
      return true;
    }
    if (p === '/auth/logout') {
      logoutCalls += 1;
      await json({});
      return true;
    }
    return false;
  };
  const handleApi = async (req, p, json) => {
    if (p !== '/api/desktop/state') return false;
    if (req.method() === 'GET') {
      await json({ owner_id: 'user-1', windows: WINDOWS, active_window_id: 'w-settings', icon_positions: {}, revision });
      return true;
    }
    putStarted.resolve();
    try {
      await releasePut.promise;
      await json({ revision: 'sha256:' + 'e'.repeat(64) });
    } catch (_err) {
      // Request/context closed during a red run.
    }
    return true;
  };
  const { context, page } = await openMock(browser, { handleAuth, handleApi });
  try {
    await readyMock(page);
    // A layout edit starts a PUT that is held (hung network); the save stays outstanding.
    await page.locator('[data-window][data-window-id="w-settings"] [data-window-minimize]').click();
    await putStarted.promise;
    await page.locator('[data-desk-menu-button]').click();
    await expect(page.locator('[data-prompt-surface-logout]')).toBeVisible();
    await page.evaluate(() => {
      window.__layoutChoiceSeen = false;
      const check = () => { if (document.querySelector('[data-desktop-layout-choice]')) window.__layoutChoiceSeen = true; };
      const observer = new MutationObserver(check);
      observer.observe(document.body, { childList: true, subtree: true, attributes: true });
      check();
      window.__layoutChoiceObserver = observer;
    });
    const clickedAt = Date.now();
    await page.locator('[data-prompt-surface-logout]').click();
    // Deliberate logout is now in its bounded wait for the outstanding save.
    await page.waitForTimeout(100);
    // Deterministic forced expiry/session loss while the bounded wait is pending.
    sessionAuth = false;
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    await expect(page.locator('.app-root')).toHaveAttribute('data-auth-state', 'signed_out', { timeout: 10000 });
    const remaining = Math.max(0, 1000 - (Date.now() - clickedAt));
    if (remaining > 0) await page.waitForTimeout(remaining);
    // The old bounded-wait deadline must not open a stale choice on the public/expired shell.
    await expect(page.locator('[data-desktop-layout-choice]')).toHaveCount(0);
    await expect(page.locator('[data-desktop-layout-confirm-logout]')).toHaveCount(0);
    expect(await page.evaluate(() => window.__layoutChoiceSeen)).toBe(false);
    expect(logoutCalls).toBe(0);
  } finally {
    releasePut.resolve();
    await context.close();
  }
});

test('stale live GET from an old base cannot overwrite an accepted save; next save uses the accepted base', async ({ browser }) => {
  const R0 = 'sha256:' + '0'.repeat(64);
  const R_STALE = 'sha256:' + '2'.repeat(64);
  const R_ACCEPTED = 'sha256:' + '1'.repeat(64);
  const R_NEXT = 'sha256:' + '3'.repeat(64);
  let currentRevision = R0;
  let serverState = {
    windows: WINDOWS.map((w) => ({ ...w })),
    active_window_id: 'w-settings',
  };
  let getCount = 0;
  const get2Started = deferred();
  const releaseGet2 = deferred();
  const putBodies = [];
  const handleApi = async (req, p, json) => {
    if (p !== '/api/desktop/state') return false;
    if (req.method() === 'GET') {
      getCount += 1;
      if (getCount === 1) {
        await json({ owner_id: 'user-1', ...serverState, icon_positions: {}, revision: currentRevision });
        return true;
      }
      if (getCount === 2) {
        get2Started.resolve();
        try {
          await releaseGet2.promise;
          await json({
            owner_id: 'user-1',
            windows: WINDOWS.map((w) => ({ ...w, title: 'Stale' })),
            active_window_id: 'w-settings',
            icon_positions: {},
            revision: R_STALE,
          });
        } catch (_err) {
          // Request/context closed during a red run.
        }
        return true;
      }
      await json({ owner_id: 'user-1', ...serverState, icon_positions: {}, revision: currentRevision });
      return true;
    }
    const body = JSON.parse(req.postData() || '{}');
    putBodies.push(body);
    if (body.expected_revision !== currentRevision) {
      await json({ error: 'desktop state changed' }, 409);
      return true;
    }
    currentRevision = currentRevision === R0 ? R_ACCEPTED : R_NEXT;
    serverState = { windows: body.windows, active_window_id: body.active_window_id };
    await json({ revision: currentRevision });
    return true;
  };
  const { context, page, live } = await openMock(browser, { handleApi });
  try {
    await readyMock(page);
    await expect(page.locator('[data-window][data-window-id="w-settings"]')).toBeVisible();
    expect(getCount).toBe(1);
    // A live layout event starts a GET which we hold (slow network).
    await expect.poll(() => live.ws !== null).toBe(true);
    live.ws.send(JSON.stringify({
      type: 'event',
      kind: 'desktop.window_placement.updated',
      stream_seq: 1,
      payload: { source_session_id: 'another-session' },
    }));
    await get2Started.promise;
    // While the live GET is held, a local edit (maximize) is accepted by PUT with the new base.
    await page.locator('[data-window][data-window-id="w-settings"] [data-window-maximize]').click();
    await expect.poll(() => putBodies.length, { timeout: 5000 }).toBeGreaterThan(0);
    expect(putBodies[0].expected_revision).toBe(R0);
    await expect.poll(() => currentRevision, { timeout: 5000 }).toBe(R_ACCEPTED);
    await expect(page.locator('[data-window][data-window-id="w-settings"]')).toHaveAttribute('data-window-mode', 'maximized');
    // Release the stale GET (old base R0 -> stale state/revision). It must be dropped and a
    // trailing refetch must not revert the accepted UI.
    releaseGet2.resolve();
    // The stale GET result is dropped and triggers one trailing refetch (GET #3).
    await expect.poll(() => getCount, { timeout: 5000 }).toBeGreaterThanOrEqual(3);
    await expect(page.locator('[data-window][data-window-id="w-settings"]')).toHaveAttribute('data-window-mode', 'maximized', { timeout: 4000 });
    await expect(page.locator('[data-window][data-window-id="w-settings"]')).not.toContainText('Stale');
    // The next local edit must save against the accepted base, not the stale GET's token.
    await page.locator('[data-window][data-window-id="w-settings"] [data-window-minimize]').click();
    await expect.poll(() => putBodies.length, { timeout: 5000 }).toBeGreaterThan(1);
    expect(putBodies[1].expected_revision).toBe(R_ACCEPTED);
    await expect(page.locator('[data-desktop-layout-notice][data-desktop-layout-notice-kind="conflict"]')).toHaveCount(0);
    await expect(page.locator('[data-window][data-window-id="w-settings"]')).toHaveAttribute('data-window-mode', 'minimized');
  } finally {
    releaseGet2.resolve();
    await context.close();
  }
});


test('launcher footer sign-out hands over to the next account when /auth/accounts is empty', async ({ browser }) => {
  const accounts = [
    { user_id: 'user-1', email: 'x@example.com' },
    { user_id: 'user-2', email: 'y@example.com' },
  ];
  let active = 'user-1';
  const switchCalls = [];
  const handleAuth = async (req, p, json) => {
    if (p === '/auth/session') {
      const user = accounts.find((a) => a.user_id === active);
      await json({ authenticated: true, user: { id: user.user_id, email: user.email } });
      return true;
    }
    if (p === '/auth/accounts') {
      await json([]); // footer Sign out is the visible path
      return true;
    }
    if (p === '/auth/logout') {
      await json({ authenticated: false, next_user_id: 'user-2' });
      return true;
    }
    if (p === '/auth/accounts/switch') {
      const body = JSON.parse(req.postData() || '{}');
      switchCalls.push(body.user_id);
      if (body.user_id === 'user-2') {
        active = 'user-2';
        await json({ authenticated: true, active_user_id: 'user-2', user: { id: 'user-2', email: 'y@example.com' } });
      } else {
        await json({ error: 'that account is signed out', reason: 'member_signed_out' }, 403);
      }
      return true;
    }
    return false;
  };
  const handleApi = async (req, p, json) => {
    if (p !== '/api/desktop/state') return false;
    if (req.method() === 'GET') {
      await json({ owner_id: 'user-1', windows: WINDOWS, active_window_id: 'w-settings', icon_positions: {}, revision: 'sha256:' + 'f'.repeat(64) });
      return true;
    }
    await json({ revision: 'sha256:' + 'f'.repeat(64) });
    return true;
  };
  const { context, page } = await openMock(browser, { handleAuth, handleApi });
  try {
    await readyMock(page);
    await page.locator('[data-desk-menu-button]').click();
    await expect(page.locator('[data-desk-sheet]')).toBeVisible();
    await expect(page.locator('[data-prompt-surface-logout]')).toBeVisible();
    await page.locator('[data-prompt-surface-logout]').click();
    // The next-account handover must send the switch POST even though Desktop saw authenticated=false.
    await expect.poll(() => switchCalls, { timeout: 10000 }).toEqual(['user-2']);
    await expect(page.locator('.app-root')).toHaveAttribute('data-auth-state', 'signed_in', { timeout: 10000 });
    await page.locator('[data-desk-menu-button]').click();
    await expect(page.locator('[data-prompt-surface-user]')).toContainText('y@example.com');
  } finally {
    await context.close();
  }
});

test('confirmed discard switch failure keeps the conflict notice, dirty layout, and sends no automatic PUT', async ({ browser }) => {
  let putCalls = 0;
  const switchCalls = [];
  const handleAuth = async (req, p, json) => {
    if (p === '/auth/session') {
      await json({ authenticated: true, user: { id: 'user-1', user_id: 'user-1', email: 'x@example.com', display_name: 'X' } });
      return true;
    }
    if (p === '/auth/accounts') {
      await json([
        { user_id: 'user-1', email: 'x@example.com', active: true, signed_in: true },
        { user_id: 'user-2', email: 'y@example.com', active: false, signed_in: true },
      ]);
      return true;
    }
    if (p === '/auth/accounts/switch') {
      const body = JSON.parse(req.postData() || '{}');
      switchCalls.push(body.user_id);
      await json({ error: 'that account is signed out', reason: 'member_signed_out' }, 403);
      return true;
    }
    return false;
  };
  const handleApi = async (req, p, json) => {
    if (p !== '/api/desktop/state') return false;
    if (req.method() === 'GET') {
      await json({ owner_id: 'user-1', windows: WINDOWS, active_window_id: 'w-settings', icon_positions: {}, revision: 'sha256:' + '9'.repeat(64) });
      return true;
    }
    putCalls += 1;
    await json({ error: 'desktop state changed' }, 409);
    return true;
  };
  const { context, page } = await openMock(browser, { handleAuth, handleApi });
  try {
    await readyMock(page);
    await page.locator('[data-desk-menu-button]').click();
    await expect(page.locator('[data-desk-sheet-app]').first()).toBeVisible();
    await page.locator('[data-desk-sheet-app]').first().click();
    await expect(page.locator('[data-desktop-layout-notice][data-desktop-layout-notice-kind="conflict"]')).toBeVisible({ timeout: 10000 });
    expect(putCalls).toBeGreaterThan(0);
    await page.locator('[data-desk-menu-button]').click();
    await expect(page.locator('[data-desk-accounts]')).toBeVisible();
    await page.locator('[data-desk-account][data-active="false"] [data-desk-account-switch]').click();
    const choice = page.locator('[data-desktop-layout-choice]');
    await expect(choice).toBeVisible();
    const putsAtConfirm = putCalls;
    await page.locator('[data-desktop-layout-choice] [data-desktop-layout-confirm-switch]').click();
    await expect.poll(() => switchCalls, { timeout: 5000 }).toEqual(['user-2']);
    await expect(page.locator('[data-window]').first()).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('[data-desk-sheet]')).toHaveCount(0);
    await page.waitForTimeout(800);
    expect(putCalls).toBe(putsAtConfirm);
    await expect(page.locator('[data-desktop]')).toHaveAttribute('data-desktop-dirty', 'true');
    await expect(page.locator('[data-desktop-layout-notice][data-desktop-layout-notice-kind="conflict"]')).toBeVisible();
    await expect(page.locator('[data-desktop-layout-notice][data-desktop-layout-notice-kind="unconfirmed"]')).toHaveCount(0);
  } finally {
    await context.close();
  }
});
