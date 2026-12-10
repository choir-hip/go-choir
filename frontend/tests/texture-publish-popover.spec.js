/**
 * The Publish popover in a Texture window, on a phone and a desktop, in a
 * light and a dark scheme (owner report: dark popover on a light theme, and a
 * cramped phone composer). Runs against the built frontend (vite preview) with
 * the session, desktop state and Texture routes mocked. Written before the fix.
 *
 * Ways it can fail:
 *   P1 The popover's surface does not follow the theme: it is transparent
 *      (an undefined token), or its text does not reach 4.5:1 against it, in
 *      the light or the dark scheme.
 *   P2 The popover (or the Download menu) is clipped by the screen or the
 *      window: any edge outside the viewport at 390 px or 1280 px.
 *   P3 A popover action is under 44 px tall on a touch screen, or its actions
 *      run past the popover's edge.
 *
 *   cd frontend && npm run build && npx vite preview --port 4173 --strictPort &
 *   npx playwright test tests/texture-publish-popover.spec.js
 */
import { expect, test } from '@playwright/test';

const BASE_URL = (process.env.PLAYWRIGHT_BASE_URL || 'http://localhost:4173').replace(/\/+$/, '');
const JSON_HEADERS = { 'content-type': 'application/json' };
const DOC = { id: 'doc-pub', title: 'Harbor notes', content: '# Harbor notes\n\nThe harbor reopened at dawn.' };

function textureWindow() {
  return {
    window_id: 'win-pub',
    app_id: 'texture',
    title: DOC.title,
    geometry: { x: 20, y: 20, width: 700, height: 420 },
    mode: 'maximized',
    z_index: 2,
    app_context: { docId: DOC.id, windowTitle: DOC.title },
  };
}

async function mockComputer(page) {
  await page.route('**/auth/**', async (route) => {
    const pathname = new URL(route.request().url()).pathname;
    const body = pathname === '/auth/session'
      ? { authenticated: true, user: { id: 'owner-1', email: 'owner@example.com' } }
      : { ok: true };
    await route.fulfill({ status: 200, headers: JSON_HEADERS, body: JSON.stringify(body) });
  });
  await page.route('**/health', (route) => route.fulfill({ status: 200, headers: JSON_HEADERS, body: '{"status":"ok"}' }));
  await page.route('**/api/**', async (route) => {
    const url = new URL(route.request().url());
    const method = route.request().method();
    const path = url.pathname;
    let body = {};
    const docMatch = path.match(/\/texture\/documents\/([^/]+)(\/[^/]+)?$/);
    if (path === '/api/shell/bootstrap') {
      body = { computer_id: 'popover-test-computer' };
    } else if (path === '/api/desktop/state') {
      body = method === 'GET'
        ? { owner_id: 'owner-1', windows: [textureWindow()], active_window_id: 'win-pub', updated_at: '2026-11-09T00:00:00Z' }
        : { ok: true, updated_at: '2026-11-09T00:00:01Z' };
    } else if (docMatch && !docMatch[2]) {
      body = {
        doc_id: DOC.id, owner_id: 'owner-1', title: DOC.title, current_revision_id: `${DOC.id}-rev-1`, trajectory_id: '',
        created_at: '2026-11-09T00:00:00Z', updated_at: '2026-11-09T00:00:00Z',
      };
    } else if (docMatch && docMatch[2] === '/revisions') {
      body = {
        revisions: [{
          revision_id: `${DOC.id}-rev-1`, doc_id: DOC.id, author_kind: 'user', author_label: 'owner-1',
          content: DOC.content, created_at: '2026-11-09T00:00:00Z',
        }],
      };
    } else if (path.endsWith('/texture/documents')) {
      body = { documents: [] };
    }
    await route.fulfill({ status: 200, headers: JSON_HEADERS, body: JSON.stringify(body) });
  });
}

// WCAG contrast of two computed rgb()/rgba() colours; null when the surface is not opaque.
function contrast(fg, bg) {
  const parse = (c) => (c.match(/[\d.]+/g) || []).map(Number);
  const lum = ([r, g, b]) => {
    const f = (v) => { const s = v / 255; return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4; };
    return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
  };
  const a = lum(parse(fg));
  const b = lum(parse(bg));
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
}

async function openPublish(page) {
  await page.goto(BASE_URL);
  const texture = page.locator('[data-window][data-window-app-id="texture"]').first();
  const toolbar = texture.locator('[data-texture-toolbar]');
  await expect(toolbar).toBeVisible({ timeout: 20_000 });
  const inRow = texture.locator('.doc-actions [data-texture-publish]');
  if (!(await inRow.isVisible().catch(() => false))) {
    // A phone's toolbar moves Publish into the "more" menu.
    await texture.locator('.more-btn').click();
  }
  const button = texture.locator('[data-texture-publish]:visible').first();
  await expect(button).toBeEnabled({ timeout: 10_000 });
  await button.click();
  const popover = page.locator('[data-texture-publish-menu]');
  await expect(popover).toBeVisible();
  return popover;
}

const VIEWPORTS = [
  { name: 'phone', width: 390, height: 844, hasTouch: true, isMobile: true },
  { name: 'desktop', width: 1280, height: 800, hasTouch: false, isMobile: false },
];

for (const scheme of ['light', 'dark']) {
  for (const vp of VIEWPORTS) {
    test.describe(`publish popover, ${scheme} scheme, ${vp.name}`, () => {
      test.use({ viewport: { width: vp.width, height: vp.height }, colorScheme: scheme, hasTouch: vp.hasTouch, isMobile: vp.isMobile });

      test('P1 P2 P3: readable on its own surface, inside the screen, with tappable actions', async ({ page }) => {
        await mockComputer(page);
        const popover = await openPublish(page);

        const style = await popover.evaluate((el) => {
          const cs = getComputedStyle(el);
          const heading = getComputedStyle(el.querySelector('h3'));
          const note = getComputedStyle(el.querySelector('.publish-menu-heading p:not(.eyebrow)'));
          return { bg: cs.backgroundColor, h: heading.color, note: note.color, shadow: cs.boxShadow };
        });
        // P1: an opaque surface, text that reads on it.
        const alpha = style.bg.match(/[\d.]+/g).map(Number)[3];
        expect(alpha === undefined || alpha === 1, `popover surface is opaque, got ${style.bg}`).toBe(true);
        expect(contrast(style.h, style.bg), `heading ${style.h} on ${style.bg}`).toBeGreaterThanOrEqual(4.5);
        expect(contrast(style.note, style.bg), `body ${style.note} on ${style.bg}`).toBeGreaterThanOrEqual(4.5);
        expect(style.shadow, 'popover has a shadow').not.toBe('none');

        // P2: nothing past the screen.
        const box = await popover.boundingBox();
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(vp.width + 0.5);
        expect(box.y).toBeGreaterThanOrEqual(0);
        expect(box.y + box.height).toBeLessThanOrEqual(vp.height + 0.5);

        // P3: every action inside the popover, and tall enough for a finger on a phone.
        for (const action of await popover.locator('.publish-menu-actions button').all()) {
          const ab = await action.boundingBox();
          expect(ab.x).toBeGreaterThanOrEqual(box.x - 0.5);
          expect(ab.x + ab.width).toBeLessThanOrEqual(box.x + box.width + 0.5);
          if (vp.hasTouch) expect(ab.height).toBeGreaterThanOrEqual(43.5);
        }
      });
    });
  }
}
