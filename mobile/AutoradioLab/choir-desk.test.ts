// The Choir Desk's data (choir-desk.ts) and page (choir-desk.contract), written before them.
// Failure list:
//  D1 the shipped snapshot is a valid `choir.desk.snapshot.v0` and keeps every declared field.
//  D2 a wrong schema version, a missing field or a wrong type rejects the whole document; unknown fields are dropped.
//  D3 the station filter: all, core, surfaces (and media with its own); an unknown filter is "all".
//  D4 calibration Brier: (p - outcome)^2 for true and false only; the mean skips open and partial claims; none is -1.
//  D5 figures: an unmeasured paper never reads as healthy; -1 reads "n/a".
//  D6 the live front is read from the public route and parsed; offline it answers the last live read, else the shipped stories, else empty.
//  D7 the server snapshot is asked for only on refresh; a bad or failed answer keeps the shipped one.
//  D8 no clock and no randomness in the module.
//  D10 the committed snapshot holds no exact live operations (the public desk tier).
//  D9 the page is wired: page kind, title, Menu entry, URL codec and the six views' test ids.
//  D13 a doc's texture reference is not the deterministic `choir:desk:<path>`, its spoken words carry markdown, run past the clip or fail on an
//      empty summary, making it changes the doc, or a path that is not a repo doc is called transcludable.
//  D14 the Docs preview has no Listen/Stop, no reference strip, or leaves a voice playing for a doc no longer shown.
//  D11 on a local web page (and only there) the front page says why it is the snapshot's.
//  D12 the Live tab (health, computers, activity, sources) and the Architecture pipeline graph are wired from shared code.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { existsSync, readFileSync } from 'node:fs';
import { clock } from './clock.ts';
import { claimBrier, choirDesk, choirFront, closeDocPreview, deskKpis, deskTextureRef, SPOKEN_LIMIT, docPreview, DOC_PREVIEW_NOTICE, filterStations, forgetChoirDesk, meanBrier, normalizeSnapshot, parseFront, SCHEMA_VERSION, selectDocPreview } from './choir-desk.ts';
import { formatDeskURL, parseDeskURL } from './desk-layout.ts';
import { defaultTitle, kindOf } from './pages.ts';
import { localPageWithoutAPI } from './origin.ts';
import shipped from './choir-desk-snapshot.json';
import { code } from './contract-rules.ts';

const read = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
const copy = (): any => JSON.parse(JSON.stringify(shipped));

let calls: string[] = [];
let handler: (url: URL) => Response;
const offline = (): Response => { throw new TypeError('offline'); };
const json = (body: unknown, status = 200): Response => new Response(JSON.stringify(body), { status });
const apiStory = (slug: string, title: string) => ({ title, dek: 'd', section: 'us', updated_at: '2026-12-22T06:00:00Z', source_count: 3, route: { bare: `/pub/texture/${slug}` } });

beforeEach(() => {
  clock.ms = 0;
  forgetChoirDesk(); calls = [];
  handler = offline;
  globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); return handler(new URL(String(input))); }) as typeof fetch;
});
afterEach(() => { clock.ms = 0; });

describe('D1, D2 the snapshot shape', () => {
  test('the shipped snapshot is valid and unchanged by validation', () => {
    expect(SCHEMA_VERSION).toBe('choir.desk.snapshot.v0');
    expect(normalizeSnapshot(shipped)).toEqual(shipped as never);
    expect(shipped.campaign.stations.length).toBeGreaterThanOrEqual(8);
    expect(shipped.learning.strokes.map((s) => s.name)).toEqual(['Forecast', 'Outcome', 'Lesson', 'Trust']);
    expect(shipped.learning.worldMachineLaws.length).toBe(9);
    expect(JSON.stringify(shipped)).not.toMatch(/[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+\.[A-Za-z]{2,}/);
  });

  test('a wrong version, a missing field or a wrong type rejects it; unknown fields are dropped', () => {
    for (const bad of [null, 7, 'x', [], {}]) expect(normalizeSnapshot(bad)).toBeNull();
    const v = copy(); v.schemaVersion = 'choir.desk.snapshot.v1'; expect(normalizeSnapshot(v)).toBeNull();
    const m = copy(); delete m.meta.repoHead; expect(normalizeSnapshot(m)).toBeNull();
    const t = copy(); t.paper.oomKills = '0'; expect(normalizeSnapshot(t)).toBeNull();
    const a = copy(); a.campaign.stations[0] = null; expect(normalizeSnapshot(a)).toBeNull();
    const n = copy(); n.learning.calibration.meanBrier = null; expect(normalizeSnapshot(n)).toBeNull();
    const x = copy(); x.secret = 'x'; x.meta.extra = 1;
    expect(normalizeSnapshot(x)).toEqual(shipped as never);
  });
});

describe('D10 the shipped snapshot is the public tier (owner, 2026-12-22)', () => {
  test('no exact live operations', () => {
    const p = shipped.paper;
    expect([p.httpStatus, p.oomKills, p.rssGiB, p.memAvailGiB, p.readPoolWaitMs]).toEqual([-1, -1, -1, -1, -1]);
    expect([p.openAlerts, p.reasons]).toEqual([[], []]);
    expect([shipped.meta.deploySha, shipped.meta.paperSha]).toEqual(['', '']);
    expect(JSON.stringify(shipped)).not.toMatch(/\bvm-[0-9a-f]{16,}/);
  });
});

describe('D3 to D5 filtering, Brier and figures', () => {
  test('stations by category', () => {
    const all = shipped.campaign.stations;
    expect(filterStations(all, 'all')).toEqual(all);
    expect(filterStations(all, 'nonsense')).toEqual(all);
    for (const c of ['core', 'surfaces', 'media']) {
      const some = filterStations(all, c);
      expect(some.length).toBeGreaterThan(0);
      expect(some.every((s) => s.category === c)).toBe(true);
    }
  });

  test('Brier', () => {
    expect(claimBrier(0.85, 'false')).toBeCloseTo(0.7225, 10);
    expect(claimBrier(0.9, 'true')).toBeCloseTo(0.01, 10);
    expect(claimBrier(0.5, 'partial')).toBe(-1);
    expect(claimBrier(0.5, '')).toBe(-1);
    const c = (brier: number, status = 'settled') => ({ id: 'x', p: 0.5, status, outcome: '', brier, summary: '' });
    expect(meanBrier([c(0.2), c(0.4), c(-1), c(0.9, 'open')])).toBeCloseTo(0.3, 10);
    expect(meanBrier([])).toBe(-1);
    expect(meanBrier([c(-1)])).toBe(-1);
  });

  test('an unmeasured paper is never healthy', () => {
    const p = copy().paper;
    Object.assign(p, { measured: false, healthStatus: 'ok', httpStatus: -1, oomKills: -1, rssGiB: -1, memAvailGiB: -1, newestStoryMin: -1 });
    const k = deskKpis(p);
    expect(k[0]).toMatchObject({ id: 'health', value: 'not measured', tone: 'neutral' });
    expect(k.map((x) => x.id)).toEqual(['health']);
    Object.assign(p, { measured: true, healthStatus: 'broken', oomKills: 0, rssGiB: 1.5 });
    const b = deskKpis(p);
    expect(b[0]).toMatchObject({ value: 'broken', tone: 'bad' });
    expect(b.find((x) => x.id === 'oom')!.value).toBe('0');
    expect(b.find((x) => x.id === 'rss')!.value).toBe('1.5 GiB');
    // Stale snapshot (including broken) never reports 'broken' or 'bad'.
    expect(deskKpis(p, '2026-12-22T09:00:44Z', Date.parse('2026-12-25T07:00:00Z'))).toEqual([
      { id: 'health', label: 'Paper health', value: 'stale (unmeasured)', tone: 'neutral' },
    ]);
    expect(deskKpis(p, '2026-12-22T09:00:44Z', 0)).toEqual([
      { id: 'health', label: 'Paper health', value: 'stale (unmeasured)', tone: 'neutral' },
    ]);
    expect(deskKpis(p, '2026-12-22T09:00:44Z', Date.parse('2026-12-22T09:05:00Z'))[0]).toMatchObject({
      value: 'broken', tone: 'bad',
    });
  });
});

describe('D6 the live front', () => {
  test('parses the public route', async () => {
    handler = () => json({ stories: [apiStory('a', 'A'), { title: '', route: { bare: '/pub/texture/b' } }, { title: 'C', route: { bare: 'https://evil.example/x' } }] });
    const f = await choirFront(0);
    expect(calls[0]).toBe('https://choir.news/api/platform/publications/front?limit=8');
    expect(f.source).toBe('live');
    expect(f.stories).toEqual([{ title: 'A', dek: 'd', section: 'us', updatedAt: '2026-12-22T06:00:00Z', sources: 3, route: '/pub/texture/a' }]);
    expect(parseFront({ nope: 1 })).toEqual([]);
  });

  test('offline: the last live read, else the shipped stories', async () => {
    const first = await choirFront(0);
    expect(first.source).toBe(shipped.liveFront.stories.length > 0 ? 'snapshot' : 'empty');
    expect(first.stories).toEqual(shipped.liveFront.stories);
    handler = () => json({ stories: [apiStory('a', 'A')] });
    await choirFront(1);
    handler = () => json({ error: 'down' }, 503);
    const after = await choirFront(2);
    expect(after.source).toBe('cached');
    expect(after.stories.map((s) => s.title)).toEqual(['A']);
  });
});

describe('D7 the desk view', () => {
  test('opens on the shipped data without asking the server', async () => {
    const v = await choirDesk('core', 0);
    expect(calls).toEqual([]);
    expect(v.origin).toBe('snapshot');
    expect(v.snapshot.campaign.stations.every((s) => s.category === 'core')).toBe(true);
    expect(v.snapshot.meta).toEqual(shipped.meta);
  });

  test('refresh keeps the shipped one when the answer fails or is another shape', async () => {
    for (const h of [offline, () => json({ error: 'unauthorized' }, 401), () => json({ schemaVersion: 'other' })]) {
      forgetChoirDesk(); handler = h;
      const v = await choirDesk('all', 1);
      expect(v.origin).toBe('snapshot');
      expect(v.note).not.toBe('');
    }
    expect(calls[0]).toBe('https://choir.news/api/desk/choir/snapshot');
  });

  test('refresh takes a valid server snapshot and keeps it', async () => {
    const server = copy(); server.meta.repoHead = 'server1';
    handler = () => json(server);
    expect((await choirDesk('all', 1)).snapshot.meta.repoHead).toBe('server1');
    handler = offline;
    const again = await choirDesk('media', 0);
    expect(again.origin).toBe('server');
    expect(again.snapshot.meta.repoHead).toBe('server1');
  });
});

describe('D11 a local web page', () => {
  test('the status says why the stories are the snapshot\u2019s', async () => {
    const before = Object.getOwnPropertyDescriptor(globalThis, 'location');
    Object.defineProperty(globalThis, 'location', { configurable: true, value: { origin: 'http://localhost:8080' } });
    try {
      handler = () => json({ error: 'no' }, 404);
      const front = await choirFront(0);
      expect(front.source).toBe('snapshot');
      expect(front.stories.length).toBeGreaterThan(0);
      expect(front.status).toContain('a page on this machine');
    } finally { if (before) Object.defineProperty(globalThis, 'location', before); else delete (globalThis as { location?: unknown }).location; }
    expect((await choirFront(0)).status).toBe('The front page could not be read just now.');
    expect(localPageWithoutAPI('https://choir.news', 'http://localhost:8080')).toBe(false);
    expect(localPageWithoutAPI('', 'https://choir.news')).toBe(false);
  });
});

describe('D8, D9 purity and wiring', () => {
  test('no clock or randomness', () => {
    const src = read('./choir-desk.ts').split('\n').map(code).join('\n');
    expect(src).not.toMatch(/Date\.now|new Date\(|Math\.random|performance\.now/);
  });

  test('the page kind, title and URL', () => {
    expect(kindOf('choir-desk:')).toBe('choir-desk');
    expect(defaultTitle('choir-desk:')).toBe('Choir Desk');
    expect(parseDeskURL('/p/choir-desk')).toEqual({ kind: 'window', address: 'choir-desk:' });
    expect(formatDeskURL('choir-desk:')).toBe('/p/choir-desk');
  });

  test('the contracts wire the page, the menu entry and the six views', () => {
    expect(read('./app.contract')).toContain('members "./members-choirdesk.contract"');
    expect(read('./pages.contract')).toContain('ChoirDeskPage(address=address, title=title)');
    expect(read('./launcher.contract')).toContain('KeyGlyph(slug="choir-desk", name="Choir Desk", address="choir-desk:"');
    const page = read('./choir-desk.contract');
    for (const id of ['choir-desk-tabs', 'choir-desk-overview', 'choir-desk-live', 'choir-desk-campaign', 'choir-desk-learning', 'choir-desk-architecture', 'choir-desk-docs', 'choir-desk-origin', 'choir-desk-refresh']) expect(page).toContain(id);
    for (const id of ['ChoirTab(id="live", label="Live")', 'choir-desk-live-health', 'choir-desk-live-computers-empty', 'choir-desk-live-activity-empty', 'GraphPanel(gv=gv, idPrefix="choir-desk-v4", onSelect=chdV4Set)', 'choir-desk-v4-briefing', 'choir-desk-v4-health', 'choir-desk-v4-architecture']) expect(page).toContain(id);
    expect(read('./members-choirdesk.contract')).toContain('resource cht = choirTelemetry(au.signedIn, chdTick) when chdShown as shape ChoirTelemetryView');
    expect(read('./app.contract')).toContain('cht');
    expect(read('./app.ts')).toContain('choirTelemetry: ([signedIn, tick]) => choirTelemetry(');
  });
});

describe('D12 the Live tab data and the Architecture graph', () => {
  test('the snapshot view carries the layered pipeline graph of the after stages', async () => {
    const v = await choirDesk('all', 0);
    const after = shipped.architecture.pipelineStages.filter((s) => s.phase === 'after');
    expect(v.pipelineGraph.id).toBe('choir-pipeline');
    expect(v.pipelineGraph.nodeCount).toBe(after.length);
    expect(v.pipelineGraph.edgeCount).toBe(after.length - 1);
    expect(v.pipelineGraph.hasCycle).toBe(false);
    expect(v.pipelineGraph.layers.length).toBe(after.length);
    expect(v.pipelineGraph.layers[0].nodes[0].label).toContain('webxtract');
    expect(v.pipelineGraph.layers[0].nodes[0].outgoing[0]).toEqual({ from: 'stage-1', to: 'stage-2', label: 'feeds' });
    const page = read('./choir-desk-graph.contract');
    for (const id of ['choir-desk-graph', 'choir-desk-graph-layer-', 'choir-desk-graph-node-', 'choir-desk-graph-edge-', 'choir-desk-graph-cycle']) expect(page).toContain(id);
  });

  test('Live has a signed-out public live read and stale-safe snapshot fallback with zero owner figures', async () => {
    const { telemetryFromSnapshot, choirTelemetry } = await import('./choir-desk-telemetry.ts');
    const snap = normalizeSnapshot(shipped)!;
    const staleSnap = copy();
    staleSnap.meta.generatedAt = '2026-12-22T09:00:44Z';
    staleSnap.paper.measured = true;
    staleSnap.paper.healthStatus = 'broken';
    const staleView = telemetryFromSnapshot(staleSnap, Date.parse('2026-12-25T07:00:00Z'));
    expect(staleView.origin).toBe('snapshot');
    expect(staleView.tier).toBe('public');
    expect(staleView.health.status).toBe('unknown');
    expect(staleView.healthTone).toBe('neutral');
    expect(staleView.healthWord).toBe('Unmeasured');
    const freshView = telemetryFromSnapshot(staleSnap, Date.parse('2026-12-22T09:01:00Z'));
    expect(freshView.health.status).toBe('broken');
    expect([freshView.health.diskUsedPct, freshView.health.walMiB, freshView.health.pendingRoutes, freshView.health.lastFlushAt]).toEqual([-1, -1, -1, '']);
    expect(freshView.activity.length).toBe(snap.campaign.releases.length);
    let asked = 0;
    const live = await choirTelemetry({ signedIn: false, tick: 0 }, async () => { asked += 1; return { body: {}, serverTime: 0 }; }, snap, async () => { throw new Error('offline'); });
    expect(asked).toBe(0);
    expect(live.origin).toBe('snapshot');
    expect(live.tier).toBe('public');
    expect(live.health.diskUsedPct).toBe(-1);
    const overview = read('./choir-desk.contract');
    expect(overview).toContain('derive liveHealth = cht.origin == "live" and not cht.stale');
  });
});

describe('D13 Docs tab read-only document preview', () => {
  test('selecting a doc previews its metadata and summary without mutating the snapshot or source', () => {
    const path = 'docs/choir-doctrine.md';
    const before = JSON.stringify(shipped);
    const sourceUrl = new URL('../../' + path, import.meta.url);
    const sourceBefore = existsSync(sourceUrl) ? readFileSync(sourceUrl, 'utf8') : null;
    const selected = selectDocPreview(shipped.docs.items, '', path);
    expect(selected.path).toBe(path);
    const p = selected.preview;
    expect(p).not.toBeNull();
    expect(p!.path).toBe(path);
    expect(p!.title).toBe('Choir Doctrine');
    expect(p!.standing).toBe('governing');
    expect(p!.role).toBe('doctrine');
    expect(p!.summary).toBe('Normative architecture.');
    expect(p!.notice).toBe(DOC_PREVIEW_NOTICE);
    expect(p!.notice).toBe('Read-only preview — source file unchanged');
    expect(p!.sections).toEqual([{ label: 'Summary', body: 'Normative architecture.' }]);
    expect(JSON.stringify(shipped)).toBe(before);
    if (sourceBefore !== null) expect(readFileSync(sourceUrl, 'utf8')).toBe(sourceBefore);
    expect(docPreview(shipped.docs.items, 'docs/not-a-doc.md')).toBeNull();
    expect(docPreview(shipped.docs.items, '')).toBeNull();
  });

  test('preview formats headings into sections and fills missing metadata cleanly', () => {
    const items = [
      { path: 'notes/brief.md', title: 'Brief', standing: '', role: '', summary: '# Scope\nFirst line.\nStill first.\n## Open questions\nSecond.' },
      { path: 'notes/empty.md', title: 'Empty', standing: 'building', role: 'note', summary: '' },
    ];
    const itemsBefore = JSON.stringify(items);
    const preview = docPreview(items, 'notes/brief.md')!;
    expect(preview.standing).toBe('not recorded');
    expect(preview.role).toBe('document');
    expect(preview.sections).toEqual([
      { label: 'Scope', body: 'First line.\nStill first.' },
      { label: 'Open questions', body: 'Second.' },
    ]);
    expect(docPreview(items, 'notes/empty.md')!.sections).toEqual([{ label: 'Summary', body: 'No summary in this snapshot.' }]);
    expect(JSON.stringify(items)).toBe(itemsBefore);
  });

  test('closing or toggling a selected doc clears the preview', () => {
    const path = 'docs/system-map.md';
    const opened = selectDocPreview(shipped.docs.items, '', path);
    expect(opened.preview).not.toBeNull();
    const closed = selectDocPreview(shipped.docs.items, opened.path, path);
    expect(closed).toEqual({ path: '', preview: null });
    expect(closeDocPreview()).toEqual({ path: '', preview: null });
    const missing = selectDocPreview(shipped.docs.items, '', 'docs/missing.md');
    expect(missing).toEqual({ path: 'docs/missing.md', preview: null });
  });

  test('the Docs tab and members wire the read-only preview, its notice and Close preview control', () => {
    const page = read('./choir-desk.contract');
    for (const id of [
      'choir-desk-doc-preview', 'choir-desk-doc-preview-notice', 'choir-desk-doc-preview-title',
      'choir-desk-doc-preview-standing', 'choir-desk-doc-preview-role', 'choir-desk-doc-preview-path',
      'choir-desk-doc-preview-summary', 'choir-desk-doc-preview-close',
    ]) expect(page).toContain(id);
    expect(page).toContain('Read-only preview — source file unchanged');
    expect(page).toContain('Close preview');
    expect(page).toContain('component ChoirDocPreview');
    expect(page).toContain('press=chdDocSelect(x.path)');
    expect(page).toContain('press=chdDocClose');
    expect(page).toContain('ChoirBlock(testId="choir-desk-doc"');
    const members = read('./members-choirdesk.contract');
    expect(members).toContain('state chdDocPath = ""');
    expect(members).toContain('derive chdDocPreview = chd.snapshot.docs.items.filter(d => d.path == chdDocPath)');
    expect(members).toContain('action chdDocSelect(path: string)');
    expect(members).toContain('action chdDocClose');
    const types = read('./choir-desk-types.contract');
    expect(types).toContain('shape ChoirDocSection');
    expect(types).toContain('shape ChoirDocPreview');
    expect(types).toContain('notice: string');
    const app = read('./app.contract');
    for (const n of ['chdDocPath', 'chdDocPreview', 'chdDocOpen', 'chdDocTitle', 'chdDocStanding', 'chdDocRole', 'chdDocSummary', 'chdDocSelect', 'chdDocClose']) expect(app).toContain(`    ${n}\n`);
  });
});

describe('D13 the doc as a texture reference', () => {
  const doc = { path: 'docs/choir-doctrine.md', title: 'Choir Doctrine', standing: 'ratified doctrine', role: 'architecture', summary: 'Normative architecture.' };

  test('deterministic reference and listening-first words; the input is not changed', () => {
    const before = JSON.stringify(doc);
    const a = deskTextureRef(Object.freeze({ ...doc }));
    expect(a).toEqual({ ref: 'choir:desk:docs/choir-doctrine.md', kind: 'choir.desk.texture_ref.v0', title: 'Choir Doctrine', standing: 'ratified doctrine', role: 'architecture', transcludable: true, spokenText: 'Choir Doctrine. ratified doctrine architecture. Normative architecture.' });
    expect(deskTextureRef(doc)).toEqual(a);
    expect(JSON.stringify(doc)).toBe(before);
  });
  test('markdown is read as words', () => {
    const t = deskTextureRef({ ...doc, title: 'The `tape`', summary: '## Head\n- **bold** and *soft* `code_name` [a link](docs/x.md)\n> quoted #1' }).spokenText;
    expect(t).toBe('The tape. ratified doctrine architecture. Head. bold and soft code_name a link quoted #1.');
  });
  test('empty and missing fields still read cleanly', () => {
    const t = deskTextureRef({ path: 'docs/a.md', title: 'A', standing: '', role: '', summary: '' });
    expect(t.spokenText).toBe('A. No summary in this snapshot.');
    expect(deskTextureRef({ path: 'docs/a.md', title: 'A' } as never).spokenText).toBe(t.spokenText);
  });
  test('a long summary is clipped at a sentence or a word', () => {
    const t = deskTextureRef({ ...doc, summary: 'Alpha beta gamma. '.repeat(200) }).spokenText;
    expect(t.length).toBeLessThanOrEqual(SPOKEN_LIMIT);
    expect(t.endsWith('gamma.')).toBe(true);
    const w = deskTextureRef({ ...doc, summary: 'word '.repeat(500) }).spokenText;
    expect(w.length).toBeLessThanOrEqual(SPOKEN_LIMIT);
    expect(w.endsWith('word\u2026')).toBe(true);
  });
  test('only a plain repo doc path is transcludable', () => {
    for (const path of ['', '/etc/passwd', '../x.md', 'docs/../x.md', 'https://x.test/a.md', 'docs/a b.md']) expect(deskTextureRef({ ...doc, path }).transcludable).toBe(false);
  });
  test('the view carries one reference per listed doc', async () => {
    const v = await choirDesk('all', 0);
    expect(v.textures).toEqual(v.snapshot.docs.items.map(deskTextureRef));
  });
});

describe('D14 Listen and the reference strip are wired', () => {
  test('contract and members', () => {
    const page = read('./choir-desk.contract'), members = read('./members-choirdesk.contract'), app = read('./app.ts');
    expect(page).toContain('testId="choir-desk-doc-listen"');
    expect(page).toContain('testId="choir-desk-doc-ref"');
    expect(page).toContain('"Transcludable in Autopaper"');
    expect(members).toContain('mutation chdSpeak as shape ChoirListen');
    expect(members).toContain('mutation chdHush as shape ChoirListen');
    expect(members).toContain('task chdHushAway');
    expect(app).toContain('deskListen(');
    expect(app).toContain('deskHush(');
  });
});
