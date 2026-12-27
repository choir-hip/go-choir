// The Exact 3 static build assumes the origin's root; choir.news serves it under /exact3/. Failure list:
//  R1 every root-absolute reference to an emitted file moves under /exact3/ (preview script, icon, manifest, motion import, image and media
//     lookups): one left at the root would load from the desktop at /.
//  R2 <base href="/exact3/"> once, before any URL, so relative module imports and page addresses work from a deep link.
//  R3 the manifest starts, scopes and finds icons under /exact3/, with an install identity of its own.
//  R4 upstream drift (an expected reference not found exactly once) refuses and writes nothing.
//  R5 a root reference this list does not know refuses and writes nothing.
//  R6 shell.html equals index.html (the proxy answers page addresses with it); 404.html is dropped.
//  R7 routes.json lists only content-named files whose bytes were not rewritten (they are cached for good).
//  R8 app.version.json names the built commit; anything but a full commit id is refused.
//  R9 a second run refuses.
//  R10 the /exact3/ frame CSP and preview mount policy are scoped: HTTPS source and local blob PDF/mail
//      frames mount non-isolated, local PDF blobs omit the iframe sandbox Chromium refuses, other frames
//      keep sandbox, isolated frames keep exact origins, failed reads unmount, and unsafe policy refuses.
import { expect, test } from 'bun:test';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { relocate } from './relocate.ts';

const commit = 'a'.repeat(40);
const manifestName = 'assets/app.111111111111.webmanifest';
const previewName = 'exact-preview.222222222222.mjs';
const cspMeta = '<meta http-equiv="Content-Security-Policy" content="frame-src https://www.youtube.com">';
const previewSource = readFileSync(new URL('./preview.fixture.mjs', import.meta.url), 'utf8');
const index = '<!doctype html><html><head><meta charset="utf-8"><title>t</title>'
  + cspMeta
  + '<script type="module" src="/exact-preview.222222222222.mjs"></script>'
  + '<link rel="icon" href="/assets/appicon/default.333333333333.png"><link rel="manifest" href="/' + manifestName + '">'
  + "<script>import('/exact-motion.444444444444.mjs');import(\"./exact-modules.555555555555.mjs\");"
  + "a='/'+$imageAssets[k];b='/'+$mediaAssets[k]</script></head></html>";

function build(extra: Record<string, string> = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'choir-relocate-'));
  const files: Record<string, string> = {
    'index.html': index,
    '404.html': '<a href="/assets/appicon/default.333333333333.png">',
    [previewName]: previewSource,
    'exact-motion.444444444444.mjs': "new URL('motion.666666666666.wasm', import.meta.url)",
    'exact-modules.555555555555.mjs': 'm',
    'motion.666666666666.wasm': 'w',
    'exact-app-modules/777777777777/index.mjs': 'export const a = "/api/files";',
    'assets/appicon/default.333333333333.png': 'png',
    [manifestName]: JSON.stringify({ id: 'news.choir.autoradio', start_url: '/', icons: [{ src: '/assets/appicon/default.333333333333.png' }] }),
    ...extra,
  };
  for (const [name, body] of Object.entries(files)) {
    mkdirSync(dirname(join(dir, name)), { recursive: true });
    writeFileSync(join(dir, name), body);
  }
  return dir;
}
const read = (dir: string, name: string) => readFileSync(join(dir, name), 'utf8');

test('R1 R2 R3 R6 R7 R8 the build moves under /exact3/', () => {
  const dir = build();
  try {
    relocate(dir, commit);
    const html = read(dir, 'index.html');
    expect(html).toContain('<meta charset="utf-8"><base href="/exact3/">');
    for (const moved of ['src="/exact3/exact-preview.', 'href="/exact3/assets/appicon/', 'href="/exact3/' + manifestName,
      "import('/exact3/exact-motion.", "'/exact3/'+$imageAssets[k]", "'/exact3/'+$mediaAssets[k]"]) expect(html).toContain(moved);
    expect(read(dir, 'shell.html')).toBe(html);
    // R10: scoped frame policy keeps the build's preview origin and adds only what embedded source
    // pages (https), same-origin documents and local blob PDFs need; no wildcard or http frame source.
    expect(html).toContain('<meta http-equiv="Content-Security-Policy" content="frame-src https://www.youtube.com \'self\' https: blob:">');
    expect(html).not.toContain('frame-src *');
    expect(html).not.toContain('http:');
    expect(html.match(/Content-Security-Policy/g)).toHaveLength(1);
    expect(existsSync(join(dir, '404.html'))).toBe(false);
    const manifest = JSON.parse(read(dir, manifestName));
    expect(manifest.start_url).toBe('/exact3/');
    expect(manifest.scope).toBe('/exact3/');
    expect(manifest.id).toBe('news.choir.autoradio.exact3');
    expect(manifest.icons[0].src).toBe('/exact3/assets/appicon/default.333333333333.png');
    const routes = JSON.parse(read(dir, 'routes.json'));
    expect(routes.base).toBe('/exact3/');
    expect(Object.values(routes.files).sort()).toEqual([
      'assets/appicon/default.333333333333.png', 'exact-app-modules/777777777777/index.mjs', 'exact-modules.555555555555.mjs',
      'exact-motion.444444444444.mjs', 'motion.666666666666.wasm',
    ]);
    // R10: the preview mount policy is scoped for /exact3/: HTTPS source pages and local blob PDF/mail
    // frames mount only when non-isolated; local PDF blobs omit the iframe sandbox that blocks Chromium's
    // PDF viewer while other frames keep it; isolated allow-same-origin frames (YouTube) keep exact-origin
    // membership and reject the page origin. app:/ sources resolve through choirPreviewUrl.
    const preview = read(dir, previewName);
    expect(preview).toContain('async function update(host)');
    expect(preview).toContain("const authored = host.getAttribute('src')");
    expect(preview).toContain("const updateSeq = (updates.get(host) || 0) + 1;");
    expect(preview).toContain("if (!host.isConnected || host.getAttribute('src') !== authored || updates.get(host) !== updateSeq) return");
    expect(preview).toContain("authored.split('#')[0].toLowerCase().endsWith('.pdf')");
    expect(preview).toContain("if (host.isConnected && host.getAttribute('src') === authored && updates.get(host) === updateSeq) unmount(host);");
    expect(preview).toContain('previous.localPdf === localPdf');
    expect(preview).toContain("(localPdf && (isolated || source.protocol !== 'blob:' || source.origin !== location.origin))");
    expect(preview).toContain("if (!localPdf) element.setAttribute('sandbox', sandbox);");
    expect(preview).toContain("typeof globalThis.choirPreviewUrl === 'function'");
    expect(preview).toContain('origins.has(source?.origin)');
    expect(preview).toContain("!isolated && (source.protocol === 'https:' || (source.protocol === 'blob:' && source.origin === location.origin))");
    expect(preview).toContain('(isolated && sharedOrigin)');
    expect(JSON.parse(read(dir, 'app.version.json'))).toEqual({ commit });
    expect(() => relocate(dir, commit)).toThrow('already relocated');
  } finally { rmSync(dir, { recursive: true }); }
});

test('R4 R5 R8 a build this does not understand is refused untouched', () => {
  const cases: [Record<string, string>, string, string][] = [
    [{ 'index.html': index.replace("import('/exact-motion.", "import('./exact-motion.") }, commit, 'Expected one'],
    [{ 'index.html': index + "<script>fetch('/motion.666666666666.wasm')</script>" }, commit, 'Root reference'],
    [{ 'index.html': index + "<script>c='/'+$fontAssets[k]</script>" }, commit, 'Root reference'],
    [{ 'exact-modules.555555555555.mjs': 'import("/exact-app-modules/777777777777/index.mjs")' }, commit, 'Root reference'],
    [{ 'index.html': index.replace(cspMeta, '') }, commit, 'Expected one frame-src Content-Security-Policy meta tag'],
    [{ 'index.html': index + cspMeta }, commit, 'Expected one frame-src Content-Security-Policy meta tag'],
    [{ 'index.html': index.replace('frame-src https://www.youtube.com', 'frame-src *') }, commit, 'Unexpected frame-src policy'],
    [{ 'index.html': index.replace('frame-src https://www.youtube.com', 'frame-src http://www.youtube.com') }, commit, 'Unexpected frame-src policy'],
    [{ [previewName]: 'not the preview module' }, commit, 'Expected one'],
    [{ [previewName]: previewSource.replace('origins.has(source.origin)', 'origins.has(source.href)') }, commit, 'Expected one'],
    [{}, 'abc', 'commit'],
  ];
  for (const [extra, id, message] of cases) {
    const dir = build(extra);
    try {
      const before = read(dir, 'index.html');
      expect(() => relocate(dir, id)).toThrow(message);
      expect(read(dir, 'index.html')).toBe(before);
      expect(existsSync(join(dir, 'shell.html'))).toBe(false);
      expect(existsSync(join(dir, '404.html'))).toBe(true);
    } finally { rmSync(dir, { recursive: true }); }
  }
});

// The build emitter replaces /*preview.part*/ in the source with either nothing or element.part.add('frame');
// before the sandbox attribute. Both emitted forms must relocate with the sandbox anchor intact.
test('R10 both emitted preview forms relocate and strip the sandbox only for local PDFs', () => {
  const managed = previewSource.replace(
    "  element.setAttribute('sandbox', sandbox);",
    "  element.part.add('frame');element.setAttribute('sandbox', sandbox);",
  );
  expect(managed).not.toBe(previewSource);
  for (const source of [previewSource, managed]) {
    const dir = build({ [previewName]: source });
    try {
      relocate(dir, commit);
      const preview = read(dir, previewName);
      expect(preview).not.toContain('/*preview.part*/');
      if (source === managed) expect(preview).toContain("element.part.add('frame');if (!localPdf) element.setAttribute('sandbox', sandbox);");
      else expect(preview).toContain("  if (!localPdf) element.setAttribute('sandbox', sandbox);");
    } finally { rmSync(dir, { recursive: true }); }
  }
});

// Runs the relocated preview module in a mock DOM. Covers the actual iframe mount/sandbox/unmount
// behavior: Chromium refuses its PDF viewer in a sandboxed frame, so local app:/ PDF blobs omit it;
// mail HTML and HTTPS page frames keep their sandbox; a failed app-file read unmounts the old frame.
test('R10 relocated preview mounts local PDF blob without sandbox, keeps sandbox for other frames, and unmounts on failed read', async () => {
  const dir = build();
  try {
    relocate(dir, commit);
    const patched = read(dir, previewName);
    const listeners: Record<string, any> = {};
    const observers: any[] = [];
    class FakeMutationObserver {
      cb: any;
      constructor(cb: any) { this.cb = cb; observers.push(this); }
      observe() {}
      disconnect() {}
    }
    const makeIframe = () => {
      const attrs = new Map<string, string>();
      const el: any = {
        title: '', referrerPolicy: '', style: { cssText: '' }, src: '', removed: false, parent: null,
        getAttribute(name: string) { return attrs.has(name) ? attrs.get(name)! : null; },
        setAttribute(name: string, value: string) { attrs.set(name, String(value)); if (name === 'src') el.src = String(value); },
        hasAttribute(name: string) { return attrs.has(name); },
        removeAttribute(name: string) { attrs.delete(name); },
        addEventListener(name: string, fn: any) { listeners[name] = fn; },
        dispatchEvent() { return true; },
        contentWindow: { postMessage() {} },
        part: { add() {} },
        remove() { el.removed = true; if (el.parent) { const i = el.parent.children.indexOf(el); if (i >= 0) el.parent.children.splice(i, 1); } },
      };
      Object.defineProperty(el, 'sandbox', { get() { const v = attrs.get('sandbox') || ''; return { contains: (t: string) => v.split(/\s+/).includes(t) }; } });
      return el;
    };
    const makeHost = (src: string, sandbox: string) => {
      const attrs = new Map<string, string>([['src', src], ['sandbox', sandbox]]);
      const host: any = {
        title: 'Document', isConnected: true, shadowRoot: null as any,
        getAttribute(name: string) { return attrs.has(name) ? attrs.get(name)! : null; },
        setAttribute(name: string, value: string) { attrs.set(name, String(value)); },
        matches() { return true; },
        attachShadow() {
          const root = { children: [] as any[], append(child: any) { child.parent = root; root.children.push(child); } };
          host.shadowRoot = root;
          return root;
        },
      };
      return host;
    };
    const host = makeHost('app:/cache/doc-a.pdf#page=2', '');
    const doc = {
      querySelector(sel: string) {
        return sel.includes('data-preview-origins') ? { dataset: { previewOrigins: 'https://www.youtube.com' } } : null;
      },
      querySelectorAll() { return [host]; },
      createElement(tag: string) { expect(tag).toBe('iframe'); return makeIframe(); },
      body: {},
    };
    const fail = new Set<string>(), external = new Set<string>();
    let slowCount = 0, rejectSlow: (e: Error) => void = () => {};
    const slow = new Promise<string>((_, reject) => { rejectSlow = reject; });
    const mockGlobal = {
      async choirPreviewUrl(src: string) {
        const hash = src.indexOf('#'), path = hash >= 0 ? src.slice(0, hash) : src, suffix = hash >= 0 ? src.slice(hash) : '';
        if (path === 'app:/cache/slow-same.pdf' && ++slowCount === 1) return await slow;
        if (fail.has(path)) throw new Error('read failed');
        if (external.has(path)) return 'https://evil.example/frame' + suffix;
        return 'blob:https://choir.news/' + path.split('/').pop() + suffix;
      },
    };
    const trigger = () => { for (const o of observers) o.cb([{ type: 'attributes', target: host }]); };
    const tick = () => new Promise((r) => setTimeout(r, 0));
    const run = new Function('document', 'location', 'MutationObserver', 'addEventListener', 'globalThis', patched);
    run(doc, { origin: 'https://choir.news', protocol: 'https:' }, FakeMutationObserver, () => {}, mockGlobal);
    await tick();
    expect(host.shadowRoot.children).toHaveLength(1);
    let frame = host.shadowRoot.children[0];
    expect(frame.hasAttribute('sandbox')).toBe(false);
    expect(frame.src).toContain('blob:https://choir.news/doc-a.pdf');
    expect(frame.src).toContain('#page=2');

    // Mail HTML stays in the empty sandbox.
    host.setAttribute('src', 'app:/cache/mail-1.html');
    trigger();
    await tick();
    expect(host.shadowRoot.children).toHaveLength(1);
    frame = host.shadowRoot.children[0];
    expect(frame.hasAttribute('sandbox')).toBe(true);
    expect(frame.getAttribute('sandbox')).toBe('');
    expect(frame.src).toContain('blob:https://choir.news/mail-1.html');

    // A failed read of the next local document clears the old document frame.
    fail.add('app:/cache/doc-b.pdf');
    host.setAttribute('src', 'app:/cache/doc-b.pdf');
    trigger();
    await tick();
    expect(host.shadowRoot.children).toHaveLength(0);

    // An app:/ PDF path whose resolver returns an HTTPS URL is never mounted unsandboxed.
    external.add('app:/cache/doc-c.pdf');
    host.setAttribute('src', 'app:/cache/doc-c.pdf');
    trigger();
    await tick();
    expect(host.shadowRoot.children).toHaveLength(0);

    // A non-isolated HTTPS source page keeps its declared sandbox.
    host.setAttribute('src', 'https://example.com/story');
    host.setAttribute('sandbox', 'allow-scripts allow-forms');
    trigger();
    await tick();
    expect(host.shadowRoot.children).toHaveLength(1);
    frame = host.shadowRoot.children[0];
    expect(frame.getAttribute('sandbox')).toBe('allow-scripts allow-forms');

    // An isolated allow-same-origin frame keeps its sandbox for a declared origin and refuses the page's blob.
    host.setAttribute('src', 'https://www.youtube.com/embed/x');
    host.setAttribute('sandbox', 'allow-scripts allow-same-origin');
    trigger();
    await tick();
    expect(host.shadowRoot.children).toHaveLength(1);
    expect(host.shadowRoot.children[0].getAttribute('sandbox')).toBe('allow-scripts allow-same-origin');
    host.setAttribute('src', 'app:/cache/mail.html');
    trigger();
    await tick();
    expect(host.shadowRoot.children).toHaveLength(0);

    // A stale failed update for the same src cannot unmount a newer good frame.
    host.setAttribute('sandbox', '');
    host.setAttribute('src', 'app:/cache/slow-same.pdf');
    trigger();
    await tick();
    host.title = 'New title';
    trigger();
    await tick();
    expect(host.shadowRoot.children).toHaveLength(1);
    rejectSlow(new Error('old read failed'));
    await tick();
    expect(host.shadowRoot.children).toHaveLength(1);
  } finally { rmSync(dir, { recursive: true }); }
});
