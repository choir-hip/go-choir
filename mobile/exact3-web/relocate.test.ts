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
//      frames mount non-isolated, isolated frames keep exact origins, and missing/unsafe policy refuses.
import { expect, test } from 'bun:test';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { relocate } from './relocate.ts';

const commit = 'a'.repeat(40);
const manifestName = 'assets/app.111111111111.webmanifest';
const previewName = 'exact-preview.222222222222.mjs';
const cspMeta = '<meta http-equiv="Content-Security-Policy" content="frame-src https://www.youtube.com">';
const previewSource = `const origins = new Set(document.querySelector('script[data-preview-origins]').dataset.previewOrigins.split(' '));
function update(host) {
  let source;
  try { source = new URL(host.getAttribute('src')); } catch {}
  const sandbox = host.getAttribute('sandbox');
  const tokens = sandbox?.trim().split(/\\s+/).filter(Boolean);
  const valid = tokens?.every(t => ['allow-scripts','allow-forms','allow-same-origin'].includes(t));
  const isolated = tokens?.includes('allow-same-origin');
  const sharedOrigin = source?.origin === location.origin ||
    (source?.protocol === 'http:' && location.protocol !== 'http:');
  if (!source || source.username || source.password || !origins.has(source.origin) ||
      !valid || (isolated && sharedOrigin)) {
    return;
  }
}
`;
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
    // frames mount only when non-isolated; isolated allow-same-origin frames (YouTube) keep exact-origin
    // membership and still reject the page origin. app:/ sources resolve through choirPreviewUrl.
    const preview = read(dir, previewName);
    expect(preview).toContain('async function update(host)');
    expect(preview).toContain("const authored = host.getAttribute('src')");
    expect(preview).toContain("if (!host.isConnected || host.getAttribute('src') !== authored) return");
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
