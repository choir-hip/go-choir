import { expect, test } from './helpers/fixtures.js';

test('public legal routes render clean policy documents', async ({ page }) => {
  await page.goto('/privacy');
  await expect(page.locator('[data-legal-reader][data-legal-kind="privacy"]')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Choir Privacy Policy' })).toBeVisible();
  await expect(page.getByText('privacy@choir.news')).toBeVisible();
  await expect(page.getByText('Conjecture Verdict')).toHaveCount(0);

  await page.goto('/terms');
  await expect(page.locator('[data-legal-reader][data-legal-kind="terms"]')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Choir Terms of Service' })).toBeVisible();
  await expect(page.getByText('legal@choir.news')).toBeVisible();
  await expect(page.getByText('Conjecture Verdict')).toHaveCount(0);
});

test('public support route renders the support page', async ({ page }) => {
  await page.goto('/support');
  await expect(page.locator('[data-legal-reader][data-legal-kind="support"]')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Autoradio 1 Support' })).toBeVisible();
  await expect(page.getByText('000@choir.news').first()).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Deleting your account' })).toBeVisible();
  await expect(page.getByText('Choir Harmonic Intelligence Platform, Inc.').first()).toBeVisible();
  await expect(page.locator('[data-legal-reader] nav a[href="/support"]')).toHaveAttribute('aria-current', 'page');
});

test('public contact route renders the contact page', async ({ page }) => {
  await page.goto('/contact');
  await expect(page.locator('[data-legal-reader][data-legal-kind="contact"]')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Contact Choir' })).toBeVisible();
  await expect(page.getByText('Choir Harmonic Intelligence Platform, Inc.').first()).toBeVisible();
  await expect(page.getByText('Yusef Nathanson').first()).toBeVisible();
  await expect(page.getByText('000@choir.news').first()).toBeVisible();
  await expect(page.getByText('+1 617 710 3740').first()).toBeVisible();
  await expect(page.locator('[data-legal-reader] nav a[href="/contact"]')).toHaveAttribute('aria-current', 'page');
});

test('auth entry exposes privacy and terms links before registration', async ({ page }) => {
  await page.route('**/auth/session', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ authenticated: false }),
    });
  });

  // Signed out, `/` is the public landing page; Sign in opens the auth modal directly.
  await page.goto('/');
  await page.locator('[data-landing-signin]').first().click();

  await expect(page.locator('[data-auth-entry]')).toBeVisible();
  await expect(page.locator('[data-auth-entry] a[href="/privacy"]')).toBeVisible();
  await expect(page.locator('[data-auth-entry] a[href="/terms"]')).toBeVisible();
});
