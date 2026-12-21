// Render panel HTML files to PNG at exact App Store sizes (RGB, no alpha: App Store Connect refuses alpha).
//   node render.mjs <html-file>... [6.9in|6.5in|6.3in|6.1in|4.7in] [--out-dir D]
// Chromium comes from Playwright. Resolution order: $PLAYWRIGHT_MODULE (a path to the playwright package), then frontend/node_modules (the repository's own
// Playwright), then a plain import. $CHROMIUM_PATH names a browser binary when Playwright's own download is missing. No browser is downloaded here; install one with `npx playwright install chromium` in frontend/ if it is missing.
import fs from 'node:fs';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { SIZES } from './sizes.mjs';

export { SIZES };
const HERE = path.dirname(fileURLToPath(import.meta.url));

export async function loadChromium() {
  const tries = [];
  if (process.env.PLAYWRIGHT_MODULE) tries.push(() => createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE));
  tries.push(() => createRequire(path.join(HERE, '..', '..', '..', 'frontend', 'package.json'))('playwright'));
  tries.push(async () => await import('playwright'));
  for (const t of tries) {
    try { const m = await t(); const c = m.chromium || (m.default && m.default.chromium); if (c) return c; } catch { /* next */ }
  }
  throw new Error('Playwright not found: set PLAYWRIGHT_MODULE or run `pnpm install` in frontend/');
}

// Chromium's PNGs can carry an alpha channel; App Store Connect refuses those. Flatten with ffmpeg when IHDR says colour type 4 or 6.
export function flattenAlpha(file) {
  const head = fs.readFileSync(file).subarray(0, 26);
  const ctype = head[25];
  if (ctype !== 4 && ctype !== 6) return false;
  const tmp = file + '.rgb.png';
  const r = spawnSync('ffmpeg', ['-y', '-loglevel', 'error', '-i', file, '-pix_fmt', 'rgb24', tmp]);
  if (r.status !== 0) throw new Error('ffmpeg could not flatten ' + file);
  fs.renameSync(tmp, file);
  return true;
}

export async function renderPanels(files, sizeKey, outDir) {
  if (!SIZES[sizeKey]) throw new Error(`unknown size ${sizeKey} (one of ${Object.keys(SIZES).join(', ')})`);
  const [W, H] = SIZES[sizeKey];
  fs.mkdirSync(outDir, { recursive: true });
  const chromium = await loadChromium();
  const browser = await chromium.launch({ headless: true, args: ['--allow-file-access-from-files'], ...(process.env.CHROMIUM_PATH ? { executablePath: process.env.CHROMIUM_PATH } : {}) });
  const ctx = await browser.newContext({ viewport: { width: W, height: H }, deviceScaleFactor: 1 });
  try {
    for (const f of files) {
      const page = await ctx.newPage();
      await page.goto(pathToFileURL(path.resolve(f)).href);
      await page.evaluate(() => document.fonts.ready);
      await page.waitForTimeout(300);
      const out = path.join(outDir, path.basename(f).replace(/\.html$/, '.png'));
      await page.screenshot({ path: out, clip: { x: 0, y: 0, width: W, height: H } });
      flattenAlpha(out);
      console.log(out);
      await page.close();
    }
  } finally {
    await browser.close();
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const args = process.argv.slice(2);
  const files = args.filter((a) => a.endsWith('.html'));
  const sizeKey = args.find((a) => SIZES[a]) || '6.9in';
  const oi = args.indexOf('--out-dir');
  await renderPanels(files, sizeKey, path.join(oi >= 0 ? args[oi + 1] : '.', sizeKey));
}
