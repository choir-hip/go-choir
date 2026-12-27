// Move an Exact 3 static build under /exact3/. Exact 3 has no host.web.base: it names its own files from the origin's root, where the desktop at /
// would answer. Every rewrite must match exactly once and no other root reference may remain; nothing is written unless all of that holds.
// The output has the layout internal/proxy/exact_web.go serves and scripts/deploy-exact-web installs. Failure list: relocate.test.ts.
import { readdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { join, sep } from 'node:path';

export const BASE = '/exact3/';

export function relocate(dist: string, commit: string) {
  if (!/^[0-9a-f]{40}$/.test(commit)) throw Error('Expected a full commit id, got ' + JSON.stringify(commit));
  const files = readdirSync(dist, { recursive: true }).map(String)
    .filter((f) => statSync(join(dist, f)).isFile()).map((f) => f.split(sep).join('/')).sort();
  if (files.includes('routes.json')) throw Error('This build is already relocated');
  const read = (file: string) => readFileSync(join(dist, file), 'utf8');

  let index = read('index.html');
  const edits: [string, string][] = [
    ['<meta charset="utf-8">', `<meta charset="utf-8"><base href="${BASE}">`],
    [' src="/exact-preview.', ` src="${BASE}exact-preview.`],
    ['href="/assets/appicon/', `href="${BASE}assets/appicon/`],
    ['href="/assets/app.', `href="${BASE}assets/app.`],
    ["import('/exact-motion.", `import('${BASE}exact-motion.`],
    ["'/'+$imageAssets[k]", `'${BASE}'+$imageAssets[k]`],
    ["'/'+$mediaAssets[k]", `'${BASE}'+$mediaAssets[k]`],
  ];
  for (const [before, after] of edits) {
    const parts = index.split(before);
    if (parts.length !== 2) throw Error('Expected one ' + before + ' in index.html, found ' + (parts.length - 1));
    index = parts.join(after);
  }

  const manifests = files.filter((f) => f.endsWith('.webmanifest'));
  if (manifests.length !== 1) throw Error('Expected one web manifest, found ' + manifests.length);
  const manifest = JSON.parse(read(manifests[0]));
  if (manifest.start_url !== '/' || !manifest.icons?.every((i: { src: string }) => i.src.startsWith('/assets/'))) {
    throw Error('Expected a manifest for the origin root');
  }
  Object.assign(manifest, {
    id: manifest.id + '.exact3', start_url: BASE, scope: BASE,
    icons: manifest.icons.map((i: { src: string }) => ({ ...i, src: BASE + i.src.slice(1) })),
  });
  const rewritten = JSON.stringify(manifest);

  // Whatever still names an emitted file from the root, or builds a root asset address, is something this list does not know.
  // Exact 3 writes frame-src for the app's preview origins only (YouTube here). Under /exact3/ the same
  // document embeds arbitrary HTTPS source pages and local blob/same-origin PDF documents, so widen only
  // this frame-src directive; keep the original preview origins and every other policy untouched.
  const csp = /<meta http-equiv="Content-Security-Policy" content="frame-src ([^"]+)">/g;
  const cspMatches = [...index.matchAll(csp)];
  if (cspMatches.length !== 1) throw Error('Expected one frame-src Content-Security-Policy meta tag, found ' + cspMatches.length);
  const existingFrames = cspMatches[0][1].trim().split(/\s+/).filter(Boolean);
  if (existingFrames.length === 0 || existingFrames.some((s) => s === '*' || !/^https:\/\//.test(s))) {
    throw Error('Unexpected frame-src policy: ' + cspMatches[0][1]);
  }
  const frames = [...new Set([...existingFrames, "'self'", 'https:', 'blob:'])].join(' ');
  index = index.replace(cspMatches[0][0], `<meta http-equiv="Content-Security-Policy" content="frame-src ${frames}">`);

  // Exact 3 renders bound web frames as <exact-preview> mounted by the preview module, not raw iframes.
  // Widen only that module for /exact3/: isolated frames (YouTube, allow-same-origin) still require an
  // exact declared origin and reject the page origin; non-isolated frames may load HTTPS source pages
  // and our local app-file blob URLs, which the app entry resolves for PDF/mail documents. Chromium
  // refuses its PDF viewer inside a sandboxed frame, so only local app-file PDF blobs mount without
  // the iframe sandbox (matching choirPreviewUrl's .pdf suffix rule); all other frames keep it.
  const previewFiles = files.filter((f) => /^exact-preview\.[0-9a-f]{12}\.mjs$/.test(f));
  if (previewFiles.length !== 1) throw Error('Expected one exact-preview module, found ' + previewFiles.length);
  const previewFile = previewFiles[0];
  let preview = read(previewFile);
  const previewEdits: [string, string][] = [
    [
      "const frames = new Map();\nconst selector = 'exact-preview[data-exact-preview]';",
      "const frames = new Map();\nconst updates = new WeakMap();\nconst selector = 'exact-preview[data-exact-preview]';",
    ],
    [
      'function update(host) {\n  let source;\n  try { source = new URL(host.getAttribute(\'src\')); } catch {}',
      'async function update(host) {\n  const authored = host.getAttribute(\'src\');\n  const updateSeq = (updates.get(host) || 0) + 1;\n  updates.set(host, updateSeq);\n  const localPdf = typeof authored === \'string\' && authored.startsWith(\'app:/\') && authored.split(\'#\')[0].toLowerCase().endsWith(\'.pdf\');\n  let raw = authored;\n  try {\n    if (raw?.startsWith(\'app:/\') && typeof globalThis.choirPreviewUrl === \'function\') raw = await globalThis.choirPreviewUrl(raw);\n  } catch {\n    if (host.isConnected && host.getAttribute(\'src\') === authored && updates.get(host) === updateSeq) unmount(host);\n    return;\n  }\n  if (!host.isConnected || host.getAttribute(\'src\') !== authored || updates.get(host) !== updateSeq) return;\n  let source;\n  try { source = new URL(raw); } catch {}',
    ],
    [
      '  if (!source || source.username || source.password || !origins.has(source.origin) ||\n      !valid || (isolated && sharedOrigin)) {',
      '  const allowed = origins.has(source?.origin)\n    || (!!source && !isolated && (source.protocol === \'https:\' || (source.protocol === \'blob:\' && source.origin === location.origin)));\n  if (!source || source.username || source.password || !allowed ||\n      !valid || (isolated && sharedOrigin) || (localPdf && (isolated || source.protocol !== \'blob:\' || source.origin !== location.origin))) {',
    ],
    [
      '  if (previous?.url === source.href && previous.sandbox === sandbox) {',
      '  if (previous?.url === source.href && previous.sandbox === sandbox && previous.localPdf === localPdf) {',
    ],
    [
      "  const frame = {url:source.href, authored:host.getAttribute('src'), sandbox, element, port:null};",
      "  const frame = {url:source.href, authored, sandbox, localPdf, element, port:null};",
    ],
    [
      "element.setAttribute('sandbox', sandbox);",
      "if (!localPdf) element.setAttribute('sandbox', sandbox);",
    ],
  ];
  for (const [before, after] of previewEdits) {
    const parts = preview.split(before);
    if (parts.length !== 2) throw Error('Expected one ' + before + ' in ' + previewFile);
    preview = parts.join(after);
  }

  const texts = new Map(files.filter((f) => f.endsWith('.mjs')).map((f) => [f, read(f)]));
  texts.set('index.html', index).set(manifests[0], rewritten).set(previewFile, preview);
  for (const [name, text] of texts) {
    const unknown = /['"`]\/['"`]\s*\+\s*\$\w*Assets/.exec(text)?.[0]
      ?? files.flatMap((f) => [`"/${f}`, `'/${f}`, '`/' + f, `(/${f}`]).find((ref) => text.includes(ref));
    if (unknown) throw Error('Root reference left in ' + name + ': ' + unknown);
  }

  // A rewritten file keeps the name its old bytes gave it, so only untouched files may be cached for good.
  const named: Record<string, string> = {};
  for (const file of files) {
    if (file === manifests[0] || file === previewFile) continue;
    const match = /^(.*)\.[0-9a-f]{12}(\.[a-z0-9]+)$/.exec(file);
    if (match) named[match[1] + match[2]] = file;
    else if (/^exact-app-modules\/[0-9a-f]{12}\/index\.mjs$/.test(file)) named['exact-app-modules/index.mjs'] = file;
  }

  writeFileSync(join(dist, 'index.html'), index);
  writeFileSync(join(dist, 'shell.html'), index);
  writeFileSync(join(dist, manifests[0]), rewritten);
  writeFileSync(join(dist, previewFile), preview);
  writeFileSync(join(dist, 'routes.json'), JSON.stringify({ base: BASE, files: named }) + '\n');
  writeFileSync(join(dist, 'app.version.json'), JSON.stringify({ commit }) + '\n');
  rmSync(join(dist, '404.html'), { force: true });
}

if (import.meta.main) {
  const [dist, commit] = process.argv.slice(2);
  if (!dist || !commit) throw Error('Usage: relocate.ts DIST COMMIT');
  relocate(dist, commit);
}
