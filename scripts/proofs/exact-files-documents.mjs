// Rerunnable proof for item D1 (PDF and EPUB opened from Files in Exact): builds the Exact Web app with its API at a local
// origin, serves it with scripts/exact-web-local, and drives Chromium and WebKit at 1440 and 390 points with the signed-in
// Files API stubbed by this test. Fixtures are generated here: a real two-page PDF and a real EPUB with a TOC and a PNG.
//   node scripts/proofs/exact-files-documents.mjs
import { createRequire } from 'node:module';
import { spawn, spawnSync } from 'node:child_process';
import { createServer } from 'node:net';
import { deflateRawSync, deflateSync } from 'node:zlib';
import { mkdtempSync, mkdirSync, readFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const { chromium, webkit } = createRequire(new URL('../../frontend/package.json', import.meta.url))('@playwright/test');
const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const EXACT2 = process.env.EXACT2 || '/Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact-src';
const enc = (s) => new TextEncoder().encode(s);

// ---- fixtures: a two-page PDF and an EPUB with two chapters, a nav toc and one PNG --------------------------------
function makePdf() {
  const page = (text) => `BT /F1 24 Tf 72 720 Td (${text}) Tj ET`;
  const streams = [page('Page One - Lantern'), page('Page Two - Harbour')];
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>',
    '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 5 0 R >>',
    '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 6 0 R >>',
    `<< /Length ${streams[0].length} >>\nstream\n${streams[0]}\nendstream`,
    `<< /Length ${streams[1].length} >>\nstream\n${streams[1]}\nendstream`,
    '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>',
  ];
  let out = '%PDF-1.4\n';
  const offsets = [0];
  objects.forEach((body, i) => { offsets.push(out.length); out += `${i + 1} 0 obj\n${body}\nendobj\n`; });
  const xref = out.length;
  out += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
  for (let i = 1; i <= objects.length; i++) out += `${String(offsets[i]).padStart(10, '0')} 00000 n \n`;
  out += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
  return enc(out);
}
function crc32(data) {
  let c = 0xffffffff;
  for (let i = 0; i < 256; i++) { let x = i; for (let k = 0; k < 8; k++) x = (x & 1) ? (0xedb88320 ^ (x >>> 1)) >>> 0 : x >>> 1; if (!crc32.t) crc32.t = []; crc32.t[i] = x; }
  for (const b of data) c = (crc32.t[(c ^ b) & 0xff] ^ (c >>> 8)) >>> 0;
  return (c ^ 0xffffffff) >>> 0;
}
function makeZip(entries) {
  const parts = [], central = [];
  let offset = 0;
  const u16 = (n) => new Uint8Array([n & 255, (n >>> 8) & 255]);
  const u32 = (n) => new Uint8Array([n & 255, (n >>> 8) & 255, (n >>> 16) & 255, (n >>> 24) & 255]);
  const cat = (xs) => { const o = new Uint8Array(xs.reduce((n, x) => n + x.length, 0)); let p = 0; for (const x of xs) { o.set(x, p); p += x.length; } return o; };
  for (const e of entries) {
    const raw = typeof e.data === 'string' ? enc(e.data) : e.data;
    const method = e.method ?? 8;
    const comp = method === 8 ? new Uint8Array(deflateRawSync(raw)) : raw;
    const name = enc(e.name), crc = crc32(raw), flags = 0x800;
    const local = cat([u32(0x04034b50), u16(20), u16(flags), u16(method), u16(0), u16(0), u32(crc), u32(comp.length), u32(raw.length), u16(name.length), u16(0), name, comp]);
    parts.push(local);
    central.push(cat([u32(0x02014b50), u16(20), u16(20), u16(flags), u16(method), u16(0), u16(0), u32(crc), u32(comp.length), u32(raw.length), u16(name.length), u16(0), u16(0), u16(0), u16(0), u32(0), u32(offset), name]));
    offset += local.length;
  }
  const cd = cat(central);
  return cat([...parts, cd, cat([u32(0x06054b50), u16(0), u16(0), u16(entries.length), u16(entries.length), u32(cd.length), u32(offset), u16(0)])]);
}
function makePng(w = 64, h = 64) {
  const raw = Buffer.alloc((w * 4 + 1) * h);
  for (let y = 0; y < h; y++) {
    raw[y * (w * 4 + 1)] = 0;
    for (let x = 0; x < w; x++) {
      const border = x < 4 || y < 4 || x >= w - 4 || y >= h - 4;
      const o = y * (w * 4 + 1) + 1 + x * 4;
      raw[o] = border ? 40 : 219; raw[o + 1] = border ? 28 : 184; raw[o + 2] = border ? 20 : 107; raw[o + 3] = 255;
    }
  }
  const chunk = (type, data) => {
    const t = Buffer.from(type, 'ascii');
    const len = Buffer.alloc(4); len.writeUInt32BE(data.length, 0);
    const body = Buffer.concat([t, data]);
    const c = Buffer.alloc(4); c.writeUInt32BE(crc32(body), 0);
    return Buffer.concat([len, body, c]);
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(w, 0); ihdr.writeUInt32BE(h, 4); ihdr[8] = 8; ihdr[9] = 6;
  return new Uint8Array(Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk('IHDR', ihdr), chunk('IDAT', deflateSync(raw)), chunk('IEND', Buffer.alloc(0))]));
}
const PNG = makePng(64, 64);
function makeEpub() {
  const nav = '<html xmlns:epub="http://www.idpf.org/2007/ops"><body><nav epub:type="toc"><ol><li><a href="chapters/ch1.xhtml">Lantern Tale</a></li><li><a href="chapters/ch2.xhtml">Harbour Dawn</a></li></ol></nav></body></html>';
  const ch1 = '<html><head><title>One</title><script>alert("should never run")</script></head><body><h1>One</h1><p>The <em>lantern</em> was lit.</p><img src="../images/lamp.png" alt="The lamp"/><img src="https://evil.example/remote.png" alt="Remote"/></body></html>';
  const ch2 = '<html><head><title>Two</title></head><body><h1>Two</h1><p>The harbour at dawn.</p></body></html>';
  const opf = '<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>The Lantern Book</dc:title><dc:creator>Ada Writer</dc:creator><dc:language>en</dc:language></metadata><manifest><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/><item id="c1" href="chapters/ch1.xhtml" media-type="application/xhtml+xml"/><item id="c2" href="chapters/ch2.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/><itemref idref="c2"/></spine></package>';
  return makeZip([
    { name: 'mimetype', data: 'application/epub+zip', method: 0 },
    { name: 'META-INF/container.xml', data: '<?xml version="1.0"?><container><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>' },
    { name: 'OEBPS/content.opf', data: opf },
    { name: 'OEBPS/nav.xhtml', data: nav },
    { name: 'OEBPS/chapters/ch1.xhtml', data: ch1 },
    { name: 'OEBPS/chapters/ch2.xhtml', data: ch2 },
    { name: 'OEBPS/images/lamp.png', data: PNG },
  ]);
}
const PDF = makePdf();
const EPUB = makeEpub();
const PDF_TEXT = 'Page One - Lantern\fPage Two - Harbour';

function freePort() {
  return new Promise((resolve, reject) => {
    const s = createServer();
    s.on('error', reject);
    s.listen(0, '127.0.0.1', () => { const p = s.address().port; s.close(() => resolve(p)); });
  });
}
async function waitReady(url, ms = 30000) {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    try { const r = await fetch(url); if (r.ok) return; } catch { /* not up yet */ }
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error('server did not start: ' + url);
}

const port = await freePort();
const origin = `http://127.0.0.1:${port}`;
const work = mkdtempSync(join(tmpdir(), 'exact-files-documents-'));
const site = join(work, 'site');
const shots = join(work, 'shots');
mkdirSync(shots, { recursive: true });
console.log('build:', origin, '->', site);
const built = spawnSync(join(ROOT, 'scripts/build-exact-web'), ['--local', origin, '--out', site], { cwd: ROOT, env: { ...process.env, EXACT2 }, stdio: 'inherit' });
if (built.status !== 0) throw new Error('build-exact-web failed');
const server = spawn(join(ROOT, 'scripts/exact-web-local'), ['--port', String(port), '--site', site], { cwd: ROOT, stdio: 'pipe' });
server.stderr.on('data', (d) => process.stderr.write(d));
await waitReady(origin + '/');

const now = new Date().toISOString();
const rootListing = [{ name: 'Documents', type: 'directory', size: 0, modified: now }];
const PY = enc('print("hello from script.py")\n');
const docsListing = [
  { name: 'report.pdf', type: 'file', size: PDF.length, modified: now },
  { name: 'book.epub', type: 'file', size: EPUB.length, modified: now },
  { name: 'archive.bin', type: 'file', size: 12, modified: now },
  { name: 'flaky.pdf', type: 'file', size: PDF.length, modified: now },
  { name: 'script.py', type: 'file', size: PY.length, modified: now },
];
const fileBytes = { 'report.pdf': PDF, 'book.epub': EPUB, 'archive.bin': enc('opaque bytes'), 'flaky.pdf': PDF, 'script.py': PY };
const mime = { 'report.pdf': 'application/pdf', 'book.epub': 'application/epub+zip', 'archive.bin': 'application/octet-stream', 'flaky.pdf': 'application/pdf', 'script.py': 'text/x-python' };
let flakyBroken = true;
const seen = [];

const CORS = { 'access-control-allow-origin': origin, 'access-control-allow-credentials': 'true' };
function json(route, status, body) {
  return route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body), headers: CORS });
}
async function handle(route) {
  const req = route.request();
  const url = new URL(req.url());
  if (url.origin !== origin) return route.continue();
  if (url.pathname !== '/auth/session' && !url.pathname.startsWith('/api/')) return route.continue();
  seen.push(`${req.method()} ${url.pathname}`);
  if (url.pathname === '/auth/session') return json(route, 200, { authenticated: true, user: { id: 'u-proof', email: 'reader@example.test' } });
  if (url.pathname === '/api/compute/status') return json(route, 200, { computers: [{ computer_id: 'pc-proof', kind: 'interactive', current: true }] });
  if (url.pathname === '/api/files') return json(route, 200, rootListing);
  if (url.pathname === '/api/files/Documents' && req.method() === 'GET') return json(route, 200, docsListing);
  if (url.pathname.startsWith('/api/files/Documents/') && req.method() === 'GET') {
    const name = decodeURIComponent(url.pathname.slice('/api/files/Documents/'.length));
    if (name === 'flaky.pdf' && flakyBroken) return route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'busy' }), headers: { ...CORS } });
    const bytes = fileBytes[name];
    if (!bytes) return route.fulfill({ status: 404, contentType: 'application/json', body: JSON.stringify({ error: 'not found' }), headers: { ...CORS } });
    return route.fulfill({ status: 200, contentType: mime[name] || 'application/octet-stream', body: Buffer.from(bytes), headers: { ...CORS } });
  }
  if (url.pathname === '/api/texture/files/open' && req.method() === 'POST') {
    const body = JSON.parse(req.postData() || '{}');
    const name = String(body.source_path || '').split('/').pop() || 'doc';
    return json(route, 200, { doc_id: 'doc-' + name, current_revision_id: 'rev-' + name });
  }
  if (url.pathname.startsWith('/api/texture/documents/')) {
    const id = decodeURIComponent(url.pathname.slice('/api/texture/documents/'.length));
    return json(route, 200, { document: { doc_id: id, current_revision_id: 'rev-' + id.replace(/^doc-/, '') } });
  }
  if (url.pathname.startsWith('/api/texture/revisions/')) {
    return json(route, 200, { revision: { content: PDF_TEXT } });
  }
  if (url.pathname === '/api/texture/documents') return json(route, 200, { documents: [] });
  if (url.pathname.startsWith('/api/platform/publications/front')) return json(route, 200, { stories: [], sections: [] });
  if (url.pathname.startsWith('/api/platform/publications/related')) return json(route, 200, { links: [] });
  if (url.pathname.startsWith('/api/platform/podcast-clips')) return json(route, 200, { clips: [] });
  if (url.pathname.startsWith('/api/platform/publications/resolve')) return json(route, 200, { publication: {}, route: {}, artifact: {} });
  if (url.pathname.startsWith('/api/email/messages')) return json(route, 200, { messages: [], folders: [], next_cursor: '' });
  if (url.pathname === '/health') return json(route, 200, { ok: true, status: 'ok' });
  return json(route, 200, {});
}

const results = [];
const errors = [];
async function check(cond, msg) { if (!cond) throw new Error(msg); }
function win(page, width, address) {
  return width >= 840 ? page.locator(`[data-testid="desk-window-${address}"]`) : page;
}
async function assertNoAppScroll(page, label, tag) {
  const s = await page.evaluate(() => {
    const pick = (sel) => {
      const el = document.querySelector(sel);
      return el ? { scrollLeft: el.scrollLeft, scrollTop: el.scrollTop } : null;
    };
    return { app: pick('[data-testid="app"]'), stage: pick('[data-testid="desk-stage"]') };
  });
  await check(
    (!s.app || (s.app.scrollLeft === 0 && s.app.scrollTop === 0)) && (!s.stage || (s.stage.scrollLeft === 0 && s.stage.scrollTop === 0)),
    `${label} ${tag}: unexpected scroll shift ${JSON.stringify(s)}`,
  );
}
async function scenario(browserName, browserType, width, height) {
  const label = `${browserName}-${width}`;
  flakyBroken = true;
  const startSeen = seen.length;
  const context = await browserType.newContext({ viewport: { width, height }, acceptDownloads: true });
  await context.route('**/*', handle);
  const page = await context.newPage();
  const pageErrors = [];
  page.on('pageerror', (e) => {
    // WebKit reports a same-origin /auth/session fetch cancelled by our next goto as an access-control pageerror; the app's own catch handles it.
    if (browserName === 'webkit' && /\/auth\/session due to access control checks/.test(e.message)) return;
    // WebKit also reports the arranged failed download (flaky.pdf, first open) as an access-control pageerror; the app catches it and shows Try again.
    if (browserName === 'webkit' && /\/api\/files\/Documents\/flaky\.pdf\?disposition=inline due to access control checks/.test(e.message)) return;
    pageErrors.push(e.message);
  });
  const remote = [];
  page.on('request', (r) => { if (/evil\.example/.test(r.url())) remote.push(r.url()); });
  try {
    // ---- Files -> PDF from a row (scoped to its own window; exactly 1 GET on first open)
    await page.goto(origin + '/?page=file', { waitUntil: 'domcontentloaded' });
    await page.waitForSelector('[data-testid="files-row-/Documents"]', { timeout: 30000 });
    await page.click('[data-testid="files-row-/Documents"]');
    await page.waitForSelector('[data-testid="files-row-/Documents/report.pdf"]', { timeout: 15000 });
    const beforePdf = seen.length;
    await page.click('[data-testid="files-row-/Documents/report.pdf"]');
    const pdfWin = win(page, width, 'file:/Documents/report.pdf');
    await pdfWin.locator('[data-testid="doc-pages"]').waitFor({ state: 'visible', timeout: 20000 });
    await pdfWin.locator('[data-testid="doc-frame"]').waitFor({ state: 'visible', timeout: 10000 });
    await check(await pdfWin.locator('[data-testid="doc-frame"]').count() === 1, 'PDF iframe missing');
    await check(await pdfWin.locator('[data-testid="doc-open-pdf"]').isVisible(), 'PDF Open button missing');
    await check(await pdfWin.locator('[data-testid="doc-download-pdf"]').isVisible(), 'PDF Download button missing');
    await check(await pdfWin.locator('[data-testid="doc-share-pdf"]').isVisible(), 'PDF Share button missing');
    const pdfSrc = await pdfWin.locator('[data-testid="doc-frame"]').getAttribute('src');
    await check(!!pdfSrc && pdfSrc.length > 0, 'PDF iframe has no source');
    const pdfGets = seen.slice(beforePdf).filter((s) => s === 'GET /api/files/Documents/report.pdf').length;
    await check(pdfGets === 1, `expected exactly 1 GET for report.pdf, got ${pdfGets}`);
    await check(await pdfWin.locator('[data-testid="file-skeleton"]').count() === 0, 'PDF page still shows a skeleton');
    if (width >= 840) await check(await page.locator('[data-testid="desk-window-file:/Documents/report.pdf"]').count() === 1, 'wide web PDF is not in a desk window');
    else await check(await page.locator('[data-testid="desk-stage"]').count() === 0, 'phone layout has a desk stage');
    // PDF Open uses the browser's own viewer (new tab with a blob URL; headless Chromium downloads the blob PDF because it has no inline viewer plugin).
    let popup = null;
    let blobReq = '';
    let blobNav = '';
    let blobDl = null;
    const onPopup = (p) => {
      p.on('request', (r) => { if (!blobReq && /^blob:/.test(r.url())) blobReq = r.url(); });
      p.on('framenavigated', (f) => { if (!blobNav && /^blob:/.test(f.url())) blobNav = f.url(); });
      p.on('download', (d) => { if (!blobDl && /^blob:/.test(d.url())) blobDl = d; });
    };
    context.on('page', onPopup);
    try {
      [popup] = await Promise.all([context.waitForEvent('page', { timeout: 5000 }), pdfWin.locator('[data-testid="doc-open-pdf"]').click()]);
      const deadline = Date.now() + 5000;
      while (Date.now() < deadline && !blobNav && !blobDl && !/^blob:/.test(popup.url() || '')) {
        await page.waitForTimeout(50);
      }
      await check(/^blob:/.test(blobReq || blobNav || blobDl?.url() || popup.url() || ''), 'PDF Open did not open a blob URL: ' + JSON.stringify({ url: popup.url(), blobReq, blobNav, blobDl: blobDl?.url() || '' }));
      if (browserName === 'webkit') {
        await check(/^blob:/.test(blobNav || popup.url() || ''), 'WebKit PDF Open did not navigate popup to a blob URL: ' + JSON.stringify({ url: popup.url(), blobNav }));
      } else if (browserName === 'chromium') {
        if (blobDl) {
          const dlPath = await blobDl.path();
          await check(!!dlPath && Buffer.compare(readFileSync(dlPath), Buffer.from(PDF)) === 0, 'Chromium PDF Open download did not match PDF bytes');
        } else {
          await check(/^blob:/.test(blobNav || popup.url() || ''), 'Chromium PDF Open neither downloaded nor navigated to a blob URL: ' + JSON.stringify({ url: popup.url(), blobNav }));
        }
      }
    } catch (e) {
      errors.push(`${label} PDF Open popup: ${e.message.slice(0, 160)}`);
    } finally {
      context.off('page', onPopup);
      if (popup) await popup.close().catch(() => {});
    }
    await assertNoAppScroll(page, label, 'pdf');
    await page.screenshot({ path: join(shots, `${label}-pdf.png`), fullPage: false });

    // ---- EPUB from Files: chapters, TOC, picture (shot on Chapter 1), saved place, exactly 1 GET on first open
    await page.goto(origin + '/?page=file', { waitUntil: 'domcontentloaded' });
    await page.waitForSelector('[data-testid="files-row-/Documents"]', { timeout: 30000 });
    await page.click('[data-testid="files-row-/Documents"]');
    await page.waitForSelector('[data-testid="files-row-/Documents/book.epub"]', { timeout: 15000 });
    const beforeEpub = seen.length;
    await page.click('[data-testid="files-row-/Documents/book.epub"]');
    const epubWin = win(page, width, 'file:/Documents/book.epub');
    await epubWin.locator('[data-testid="doc-block-0"]').waitFor({ state: 'visible', timeout: 20000 });
    const epubGets = seen.slice(beforeEpub).filter((s) => s === 'GET /api/files/Documents/book.epub').length;
    await check(epubGets === 1, `expected exactly 1 GET for book.epub, got ${epubGets}`);
    await check((await epubWin.locator('[data-testid="doc-scroll"]').innerText()).includes('The lantern was lit.'), 'EPUB chapter text missing');
    await check(!(await epubWin.locator('[data-testid="doc-scroll"]').innerText()).includes('should never run'), 'EPUB script text leaked');
    await epubWin.locator('[data-testid="doc-image-2"]').waitFor({ state: 'visible', timeout: 10000 });
    await epubWin.locator('[data-testid="doc-image-2"]').scrollIntoViewIfNeeded();
    await page.waitForFunction((w) => {
      const scope = w >= 840 ? document.querySelector('[data-testid="desk-window-file:/Documents/book.epub"]') : document;
      const img = scope?.querySelector('[data-testid="doc-image-2"]');
      return img && img.tagName === 'IMG' && img.complete && img.naturalWidth > 0 && img.naturalHeight > 0;
    }, width, { timeout: 10000 }).catch(() => {});
    const imgOk = await page.evaluate((w) => {
      const scope = w >= 840 ? document.querySelector('[data-testid="desk-window-file:/Documents/book.epub"]') : document;
      const img = scope?.querySelector('[data-testid="doc-image-2"]');
      return img && img.tagName === 'IMG' && img.complete && img.naturalWidth > 0 && img.naturalHeight > 0;
    }, width);
    await check(imgOk, 'EPUB picture did not load');
    await check(remote.length === 0, 'EPUB requested a remote image');
    await assertNoAppScroll(page, label, 'epub-pic');
    await page.screenshot({ path: join(shots, `${label}-epub-pic.png`), fullPage: false });
    // Table of contents
    await page.click('[data-testid="content-toggle"]');
    await page.waitForSelector('[data-testid="doc-toc"]', { timeout: 5000 });
    await page.click('[data-testid="doc-toc"]');
    await page.waitForSelector('[data-testid="doc-contents"]', { timeout: 5000 });
    const tocText = await page.locator('[data-testid="doc-contents"]').innerText();
    await check(tocText.includes('Lantern Tale') && tocText.includes('Harbour Dawn'), 'EPUB TOC titles missing: ' + tocText.replace(/\n/g, ' | '));
    await page.click('[data-testid="doc-chapter-1"]');
    await page.waitForFunction((w) => {
      const scope = w >= 840 ? document.querySelector('[data-testid="desk-window-file:/Documents/book.epub"]') : document;
      return (scope?.querySelector('[data-testid="doc-scroll"]')?.textContent || '').includes('The harbour at dawn.');
    }, width, { timeout: 10000 });
    await assertNoAppScroll(page, label, 'epub');
    await page.screenshot({ path: join(shots, `${label}-epub.png`), fullPage: false });
    // Let async importedPlace persist app:/data/imported-places.json before reloading.
    await page.waitForTimeout(500);
    // reading place survives a reload
    await page.goto(origin + '/?page=file//Documents/book.epub', { waitUntil: 'domcontentloaded' });
    const epubReloadWin = win(page, width, 'file:/Documents/book.epub');
    await epubReloadWin.locator('[data-testid="doc-scroll"]').waitFor({ state: 'visible', timeout: 20000 });
    await page.waitForFunction((w) => {
      const scope = w >= 840 ? document.querySelector('[data-testid="desk-window-file:/Documents/book.epub"]') : document;
      return (scope?.querySelector('[data-testid="doc-scroll"]')?.textContent || '').includes('The harbour at dawn.');
    }, width, { timeout: 10000 });
    await check((await epubReloadWin.locator('[data-testid="doc-missing"]').count()) === 0, 'EPUB page after reload is missing');

    // ---- direct link to code file: NoPreview with Open in Texture, never an endless skeleton
    await page.goto(origin + '/?page=file//Documents/script.py', { waitUntil: 'domcontentloaded' });
    const pyWin = win(page, width, 'file:/Documents/script.py');
    await pyWin.locator('[data-testid="nopreview-card"]').waitFor({ state: 'visible', timeout: 20000 });
    await check(await pyWin.locator('[data-testid="nopreview-open-target"]').isVisible(), 'script.py Open in Texture missing');
    await check(await pyWin.locator('[data-testid="doc-skeleton"]').count() === 0, 'script.py shows doc-skeleton');
    await check(await pyWin.locator('[data-testid="file-skeleton"]').count() === 0, 'script.py shows file-skeleton');

    // ---- unsupported kind: one sentence + Download/Share
    await page.goto(origin + '/?page=file//Documents/archive.bin', { waitUntil: 'domcontentloaded' });
    const binWin = win(page, width, 'file:/Documents/archive.bin');
    await binWin.locator('[data-testid="nopreview-card"]').waitFor({ state: 'visible', timeout: 20000 });
    const note = await binWin.locator('[data-testid="nopreview-message"]').innerText();
    await check(note === 'There is no viewer for this kind of file yet, so it cannot be previewed here.', 'unsupported message: ' + note);
    await check(await binWin.locator('[data-testid="nopreview-download"]').isVisible(), 'unsupported Download missing');
    await check(await binWin.locator('[data-testid="nopreview-share"]').isVisible(), 'unsupported Share missing');
    await check(await binWin.locator('[data-testid="nopreview-download"]').count() === 1, 'unsupported Download count');
    await assertNoAppScroll(page, label, 'other');
    await page.screenshot({ path: join(shots, `${label}-other.png`), fullPage: false });

    // ---- a file that fails to load ends in a sentence and Try again (strictly scoped to flaky.pdf's window)
    await page.goto(origin + '/?page=file//Documents/flaky.pdf', { waitUntil: 'domcontentloaded' });
    const flakyWin = win(page, width, 'file:/Documents/flaky.pdf');
    await flakyWin.locator('[data-testid="nopreview-card"]').waitFor({ state: 'visible', timeout: 20000 });
    await check(await flakyWin.locator('[data-testid="nopreview-retry"]').isVisible(), 'retry button missing on failed file');
    const failNote = await flakyWin.locator('[data-testid="nopreview-message"]').innerText();
    await check(failNote === 'Could not read your files.', 'failed file message: ' + failNote);
    flakyBroken = false;
    await flakyWin.locator('[data-testid="nopreview-retry"]').click();
    await flakyWin.locator('[data-testid="doc-pages"]').waitFor({ state: 'visible', timeout: 20000 });
    await flakyWin.locator('[data-testid="doc-frame"]').waitFor({ state: 'visible', timeout: 20000 });
    await check(await flakyWin.locator('[data-testid="doc-frame"]').count() === 1, 'retried flaky.pdf has no frame in its own window');
    await assertNoAppScroll(page, label, 'retry');
    await page.screenshot({ path: join(shots, `${label}-retry.png`), fullPage: false });
    void startSeen;

    // ---- wide web desk: two file windows at once, each showing its own document (address-keyed state/info)
    if (width >= 840) {
      await page.goto(origin + '/?page=file', { waitUntil: 'domcontentloaded' });
      await page.waitForSelector('[data-testid="files-row-/Documents"]', { timeout: 30000 });
      await page.click('[data-testid="files-row-/Documents"]');
      await page.waitForSelector('[data-testid="files-row-/Documents/report.pdf"]', { timeout: 15000 });
      await page.click('[data-testid="files-row-/Documents/report.pdf"]');
      await page.waitForSelector('[data-testid="desk-window-file:/Documents/report.pdf"]', { timeout: 20000 });
      await page.click('[data-testid="desk-window-focus-file:/"]');
      await page.waitForSelector('[data-testid="files-row-/Documents/book.epub"]', { timeout: 10000 });
      await page.click('[data-testid="files-row-/Documents/book.epub"]');
      await page.waitForSelector('[data-testid="desk-window-file:/Documents/book.epub"]', { timeout: 20000 });
      await page.waitForSelector('[data-testid="desk-window-file:/Documents/report.pdf"]', { timeout: 10000 });
      await page.waitForSelector('[data-testid="desk-window-file:/Documents/report.pdf"] [data-testid="doc-frame"]', { timeout: 10000, state: 'visible' });
      await page.waitForSelector('[data-testid="desk-window-file:/Documents/book.epub"] [data-testid="doc-scroll"]', { timeout: 10000, state: 'visible' });
      await page.waitForFunction(() => (document.querySelector('[data-testid="desk-window-file:/Documents/book.epub"] [data-testid="doc-scroll"]')?.textContent || '').includes('The harbour at dawn.'), null, { timeout: 10000 });
      await check((await page.locator('[data-testid="desk-window-file:/Documents/report.pdf"] [data-testid="doc-frame"]').count()) === 1, 'PDF desk window lost its frame');
      await check(!(await page.locator('[data-testid="desk-window-file:/Documents/report.pdf"]').innerText()).includes('The harbour at dawn.'), 'PDF desk window shows the EPUB text');
      await check(await page.locator('[data-testid^="desk-window-tile-"]').count() === 0, 'retired tile control still visible');
      await check(await page.locator('[data-testid="desk-window-file:/Documents/book.epub"]').isVisible(), 'EPUB window missing');
      await page.screenshot({ path: join(shots, `${label}-two-windows.png`), fullPage: false });
    }
    await check(pageErrors.length === 0, 'page errors: ' + pageErrors.join('; '));
    results.push(`${label}: OK`);
  } catch (e) {
    errors.push(`${label}: ${e.message}`);
    try { await page.screenshot({ path: join(shots, `${label}-FAIL.png`), fullPage: false }); } catch { /* no shot */ }
  } finally {
    await context.close();
  }
}

for (const [name, type] of [['chromium', chromium], ['webkit', webkit]]) {
  for (const [w, h] of [[1440, 900], [390, 844]]) {
    let browser;
    try {
      browser = await type.launch();
      await scenario(name, browser, w, h);
    } catch (e) {
      errors.push(`${name}-${w} launch: ${e.message}`);
    } finally {
      if (browser) await browser.close().catch(() => {});
    }
  }
}
server.kill();
console.log('shots:', shots);
for (const r of results) console.log(r);
if (errors.length) { console.error('FAILURES:'); for (const e of errors) console.error(' - ' + e); process.exit(1); }
console.log('all four viewports and browsers passed');
