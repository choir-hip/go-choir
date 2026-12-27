const { chromium } = await import(process.env.PLAYWRIGHT_PATH || 'playwright');

const base = process.argv[2];
const outPrefix = process.argv[3];
const author = { 'Content-Type': 'application/json', 'X-Studio-Author': 'fixture-author' };
async function api(method, path, body, headers = {}) {
  const r = await fetch(base + path, {
    method,
    headers: body ? { 'Content-Type': 'application/json', ...headers } : headers,
    body: body ? JSON.stringify(body) : undefined,
  });
  const t = await r.text();
  let d;
  try { d = JSON.parse(t); } catch { d = t; }
  return { status: r.status, data: d };
}
function check(cond, msg) {
  if (!cond) throw new Error('CHECK FAILED: ' + msg);
  console.log('PASS ' + msg);
}
const browser = await chromium.launch({ headless: true });
const ctxA = await browser.newContext({ viewport: { width: 390, height: 844 } });
const pageA = await ctxA.newPage();
const logs = [];
pageA.on('pageerror', e => logs.push('PAGEERROR ' + e.message));
const body = p => p.locator('body').innerText();
const h1 = p => p.locator('h1').first().innerText();
const statusLine = async p => (await body(p)).split('\n').slice(-1)[0];

await pageA.goto(base + '/?client=web-a', { waitUntil: 'load' });
await pageA.waitForTimeout(1000);
check((await h1(pageA)) === 'Port closure', 'initial upstream title');
check((await body(pageA)).includes('Fork base: v0 · upstream v1'), 'initial base/upstream');
check(await pageA.locator('svg').count() >= 1, 'bounded X3WD plot renders');

// Edit title, lede, caption, layout, density and save fork
await pageA.locator('input[aria-label="Title"]').fill('Web fork title');
await pageA.locator('input[aria-label="Lede"]').fill('Web fork lede');
await pageA.locator('input[aria-label="Caption"]').fill('Web fork caption');
await pageA.locator('button', { hasText: 'Chart first: off' }).click();
await pageA.locator('button', { hasText: 'Compact: off' }).click();
const t0 = await pageA.evaluate(() => performance.now());
await pageA.locator('button', { hasText: 'Save fork' }).click();
await pageA.waitForFunction(() => document.querySelector('h1')?.innerText === 'Web fork title');
const t1 = await pageA.evaluate(() => performance.now());
const saveVisibleMs = +(t1 - t0).toFixed(2);
await pageA.waitForTimeout(500);
let s = (await api('GET', '/studio/state?client=web-a')).data;
check(s.branch && s.branch.owner === 'web-a' && s.branch.baseVersion === 1, 'web-a owns base v1 fork');
check(s.branch.doc.title === 'Web fork title' && s.branch.doc.chartFirst === true && s.branch.doc.compact === true, 'fork document saved');
check(s.upstream.version === 1 && s.upstream.doc.title === 'Port closure', 'upstream unchanged after fork');
await pageA.screenshot({ path: outPrefix + '-web-1-fork.png', fullPage: true });

// Second computer identity sees upstream unchanged
const ctxB = await browser.newContext({ viewport: { width: 390, height: 844 } });
const pageB = await ctxB.newPage();
await pageB.goto(base + '/?client=web-b', { waitUntil: 'load' });
await pageB.waitForTimeout(800);
check((await h1(pageB)) === 'Port closure', 'second computer sees unchanged upstream');
check((await body(pageB)).includes('Fork base: v0 · upstream v1'), 'second computer is on upstream base v0');

// Cross-owner write refused
const cross = await api('POST', '/studio/branch', {
  client: 'web-b', owner: 'web-a',
  doc: { title: 'stolen', lede: 'x', caption: 'y', chartFirst: false, compact: false },
});
check(cross.status === 403 && cross.data.error === 'owner_mismatch', 'cross-owner write refused 403');

// Submit then author rejects; fork survives
await pageA.locator('button', { hasText: 'Submit for approval' }).click();
await pageA.waitForTimeout(400);
check((await body(pageA)).includes('Proposal: pending'), 'proposal pending');
const rej = await api('POST', '/studio/author/reject', { client: 'web-a', message: 'Needs a shorter lede' }, author);
check(rej.status === 200 && rej.data.proposal.status === 'rejected', 'author rejection recorded');
await pageA.locator('button', { hasText: /^Refresh$/ }).click();
await pageA.waitForTimeout(500);
check((await h1(pageA)) === 'Web fork title', 'fork title retained after rejection');
check((await body(pageA)).includes('Proposal: rejected · Needs a shorter lede'), 'rejection visible');
s = (await api('GET', '/studio/state?client=web-a')).data;
check(s.upstream.version === 1, 'upstream unchanged after rejection');

// Upstream publishes v2; fork stays pinned base v1; unmerged submit is stale
const pub = await api('POST', '/studio/author/publish', { lede: 'Upstream v2 lede', caption: 'Upstream v2 caption' }, author);
check(pub.status === 200 && pub.data.upstream.version === 2, 'upstream v2 published');
await pageA.locator('button', { hasText: /^Refresh$/ }).click();
await pageA.waitForTimeout(500);
check((await body(pageA)).includes('Fork base: v1 · upstream v2'), 'fork pinned to v1 while upstream v2');
check((await h1(pageA)) === 'Web fork title', 'fork document not overwritten by upstream v2');
await pageA.locator('button', { hasText: 'Submit for approval' }).click();
await pageA.waitForTimeout(500);
check((await statusLine(pageA)) === 'Stale base · upstream v2', 'unmerged submit reports stale base');
s = (await api('GET', '/studio/state?client=web-a')).data;
check(s.upstream.version === 2 && s.branch.baseVersion === 1, 'stale submit did not change upstream or fork base');
await pageA.screenshot({ path: outPrefix + '-web-2-stale.png', fullPage: true });

// Explicit merge, submit, explicit author approval -> upstream v3 only then
await pageA.locator('button', { hasText: 'Merge upstream' }).click();
await pageA.waitForTimeout(500);
s = (await api('GET', '/studio/state?client=web-a')).data;
check(s.branch.baseVersion === 2 && s.branch.doc.title === 'Web fork title' && s.branch.doc.lede === 'Upstream v2 lede', 'explicit merge keeps fork title and adopts upstream v2 text');
await pageA.locator('button', { hasText: 'Submit for approval' }).click();
await pageA.waitForTimeout(400);
check((await body(pageA)).includes('Proposal: pending'), 'merged fork submitted');
check((await api('GET', '/studio/state?client=web-a')).data.upstream.version === 2, 'upstream still v2 before approval');
const appr = await api('POST', '/studio/author/approve', { client: 'web-a' }, author);
check(appr.status === 200 && appr.data.upstream.version === 3, 'explicit approval publishes upstream v3');
await pageA.locator('button', { hasText: /^Refresh$/ }).click();
await pageA.waitForTimeout(500);
check((await h1(pageA)) === 'Web fork title', 'author view shows approved title');
check((await body(pageA)).includes('Proposal: approved · Published as upstream v3'), 'approval status visible');
await pageB.locator('button', { hasText: /^Refresh$/ }).click();
await pageB.waitForTimeout(500);
check((await h1(pageB)) === 'Web fork title', 'second computer sees upstream v3');
await pageA.screenshot({ path: outPrefix + '-web-3-approved.png', fullPage: true });

// Offline local save, reload while API blocked, reconnect syncs the local fork
let offline = true;
await ctxA.route('**/*', route => {
  const u = route.request().url();
  if (offline && (u.includes('/studio/') || u.endsWith('/frame'))) return route.abort();
  return route.continue();
});
await pageA.locator('input[aria-label="Title"]').fill('Web offline fork');
await pageA.locator('button', { hasText: 'Save fork' }).click();
await pageA.waitForTimeout(500);
check((await h1(pageA)) === 'Web offline fork', 'offline save updates visible title');
check((await statusLine(pageA)) === 'Offline · fork saved locally', 'offline local status');
await pageA.reload({ waitUntil: 'load' });
await pageA.waitForTimeout(1600);
check((await h1(pageA)) === 'Web offline fork', 'offline reload restores local fork');
check((await statusLine(pageA)) === 'Offline · fork saved locally', 'offline reload still local');
await pageA.screenshot({ path: outPrefix + '-web-4-offline.png', fullPage: true });
offline = false;
await ctxA.unroute('**/*');
await pageA.locator('button', { hasText: /^Refresh$/ }).click();
await pageA.waitForTimeout(800);
check((await h1(pageA)) === 'Web offline fork', 'reconnect sync keeps offline fork');
s = (await api('GET', '/studio/state?client=web-a')).data;
check(s.branch.doc.title === 'Web offline fork' && s.upstream.version === 3, 'offline fork synced; upstream still v3');
console.log('METRIC saveToVisibleMs=' + saveVisibleMs);
console.log('PAGEERRORS ' + (logs.filter(x => x.startsWith('PAGEERROR')).length));
if (logs.filter(x => x.startsWith('PAGEERROR')).length) console.log(logs.join('\n'));
await browser.close();
console.log('WEB_JOURNEY_OK');
