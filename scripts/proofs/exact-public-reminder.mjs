// Failure list: no close target, accidental sign-in, reminder returns on
// launcher close, or a dismissal leaks into the next app session.
// Run against the browser host, since the contract harness has no cookie session.
import { createRequire } from 'node:module';
import assert from 'node:assert/strict';
const { chromium, expect } = createRequire(new URL('../../frontend/package.json', import.meta.url))('@playwright/test');
const browser = await chromium.launch();
try {
  for (const width of [390, 1440]) {
    const page = await browser.newPage({ viewport: { width, height: 844 } });
    await page.goto(process.argv[2] || 'https://choir.news/exact/');
    const close = page.getByTestId('signedout-dismiss');
    await expect(close).toBeVisible({ timeout: 25000 });
    await expect(close).toHaveAccessibleName('Dismiss sign-in reminder');
    const box = await close.boundingBox();
    assert(box.width >= 44 && box.height >= 44);
    await close.click();
    await expect(page.getByTestId('signedout-banner')).toBeHidden();
    await expect(page.getByTestId('signin')).toBeHidden();
    const menu = page.getByTestId('bar-mark');
    await menu.click();
    await expect(page.getByTestId('launcher-layer')).toBeVisible();
    await menu.click();
    await expect(page.getByTestId('launcher-layer')).toBeHidden();
    await expect(page.getByTestId('signedout-banner')).toBeHidden();
    await page.reload();
    await expect(close).toBeVisible({ timeout: 25000 });
    await page.context().close();
    console.log(width, 'dismiss, launcher and restart passed');
  }
} finally {
  await browser.close();
}
