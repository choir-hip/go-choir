// Texture's chrome must read from the theme, in every theme. Run:
//   node --test frontend/tests/texture-theme-tokens.test.mjs
//
// Ways it can fail (owner report: the Publish popover is dark on dark in a
// light theme):
//  T1 a popover or panel surface is a colour literal, so it ignores the theme
//     while its text follows it (TextureToolbar `.publish-menu` was #081225
//     under `--choir-text-primary`);
//  T2 a rule reads a `--choir-*` token no theme defines and gives it no
//     fallback. The property is then invalid at computed-value time: a
//     background falls to transparent, a colour to inherited, a shadow to
//     none. `--choir-surface-elevated`, `--choir-surface-raised`,
//     `--choir-text-secondary`, `--choir-shadow-lg`, `--choir-accent-soft` and
//     `--choir-border-subtle` were all used and never defined.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = join(root, 'src');
const texture = join(src, 'packages', 'texture');

function walk(dir, out = []) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walk(p, out);
    else out.push(p);
  }
  return out;
}

// Every token a theme or a stylesheet declares: theme.ts's map keys, and any
// `--choir-x:` declaration in css, svelte or html under src and the root pages.
function definedTokens() {
  const defined = new Set();
  const files = [...walk(src), join(root, 'index.html'), join(root, 'reader-chrome.css')];
  for (const file of files) {
    if (!/\.(css|svelte|ts|js|html)$/.test(file)) continue;
    const text = readFileSync(file, 'utf8');
    for (const m of text.matchAll(/(--choir-[a-z0-9-]+)\s*:/g)) defined.add(m[1]);
    for (const m of text.matchAll(/'(--choir-[a-z0-9-]+)'\s*:/g)) defined.add(m[1]);
  }
  return defined;
}

const textureFiles = walk(texture).filter((f) => f.endsWith('.svelte'));
const styleOf = (text) => [...text.matchAll(/<style[^>]*>([\s\S]*?)<\/style>/g)].map((m) => m[1]).join('\n');

test('T2: every --choir-* token Texture reads without a fallback is defined by a theme', () => {
  const defined = definedTokens();
  const undefinedUses = [];
  for (const file of textureFiles) {
    const css = styleOf(readFileSync(file, 'utf8'));
    for (const m of css.matchAll(/var\(\s*(--choir-[a-z0-9-]+)\s*([,)])/g)) {
      if (m[2] === ',') continue; // has a fallback
      if (!defined.has(m[1])) undefinedUses.push(`${file.slice(root.length + 1)}: ${m[1]}`);
    }
  }
  assert.deepEqual([...new Set(undefinedUses)].sort(), []);
});

test('T1: the Publish popover and its menus take their surface from the theme', () => {
  const css = styleOf(readFileSync(join(texture, 'TextureToolbar.svelte'), 'utf8'));
  // Every rule for the selector, since a selector may appear in several rules.
  const backgrounds = (sel) => {
    const out = [];
    let at = css.indexOf(`${sel} {`);
    while (at !== -1) {
      const body = css.slice(at, css.indexOf('}', at));
      const bg = body.match(/background:\s*([^;]+);/);
      if (bg) out.push(bg[1].trim());
      at = css.indexOf(`${sel} {`, at + 1);
    }
    return out;
  };
  for (const sel of ['.publish-menu', '.download-menu[open]']) {
    const bgs = backgrounds(sel);
    assert.ok(bgs.length > 0, `${sel} sets a background`);
    for (const bg of bgs) assert.match(bg, /^var\(--choir-/, `${sel} background is a theme token, got ${bg}`);
  }
});

test('T1: no Texture surface or text colour is a hex literal', () => {
  const offenders = [];
  for (const file of textureFiles) {
    const css = styleOf(readFileSync(file, 'utf8'));
    css.split('\n').forEach((line, i) => {
      if (/^\s*(background|background-color|color|border(-[a-z]+)?-color):[^;]*#[0-9a-fA-F]{3,8}\b/.test(line)) {
        offenders.push(`${file.slice(root.length + 1)} style line ${i + 1}: ${line.trim()}`);
      }
    });
  }
  assert.deepEqual(offenders, []);
});
