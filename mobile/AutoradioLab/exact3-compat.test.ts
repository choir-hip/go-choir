// The Contract spellings that compile on the pinned Exact 2 checkout AND on Exact 3 (docs/changes/2026-12-19-autoradio-exact3-prep-bugs-and-warnings.md). A source-level guard, like the other
// contract pin tests here: the compilers are the proof, this keeps a spelling that only one of them takes from coming back between a build and the cutover.
//  X1 no swipe attribute: `swipe=`/`swipe-follow` is Exact 2 only, `swipeleft=` Exact 3 only; the Up next row removes with a labelled button.
//  X2 a `press` on a `box` or a `text` names a role (Exact 3 refuses a press on no control: `lower-press-not-control`).
//  X3 `align-items` / `justify-content` are not written on a `box` (display: block ignores them: `lower-flex-on-block`).
//  X4 a `for` is not keyed by its own index, in the files this change keyed by what the record keeps (`lower-key-position`).
//  X5 an action does not read a state after assigning it, in the files this change fixed (a `let` binds the value first: `analyze-read-after-assign`).
//  X6 every block of a parsed document has its `citeRows` field, so a page row never searches the document's list (`lower-row-lookup`).
import { describe, expect, test } from 'bun:test';
import { readdirSync, readFileSync } from 'node:fs';
import { block } from './reader-parse.ts';

const here = new URL('.', import.meta.url);
const files = readdirSync(here).filter((f) => f.endsWith('.contract') && !f.endsWith('.test.contract')).sort();
const read = (f: string): string => readFileSync(new URL(f, here), 'utf8');
const lines = (f: string): { n: number; text: string }[] => read(f).split('\n').map((text, i) => ({ n: i + 1, text }));
const code = (l: string): string => l.replace(/^\s*\/\/.*$/, '');

describe('Contract spellings that compile on Exact 2 and Exact 3', () => {
  test('X1 no swipe attribute anywhere; the Up next row has a labelled Remove button', () => {
    const bad: string[] = [];
    for (const f of files) for (const l of lines(f)) if (/\s(swipe|swipeleft|swiperight|swipe-follow|swipe-flick)=/.test(code(l.text))) bad.push(`${f}:${l.n}`);
    expect(bad).toEqual([]);
    const radio = read('radio.contract');
    expect(radio).toContain('button press=radioDo("remove", r.id) testId=`radio-next-remove-${r.n}`');
    expect(radio).toContain('aria-label=`Remove ${r.title} from up next`');
  });
  test('X2 a press on a box or a text carries role="button"', () => {
    const bad: string[] = [];
    for (const f of files) for (const l of lines(f)) {
      const t = code(l.text);
      if (/^\s*(box|text)\b/.test(t) && / press=/.test(t) && !/role="(button|tab|menuitem|link|switch|checkbox|radio)"/.test(t)) bad.push(`${f}:${l.n}: ${t.trim().slice(0, 80)}`);
    }
    expect(bad).toEqual([]);
  });
  test('X3 no box lays out its children with align-items or justify-content', () => {
    const bad: string[] = [];
    for (const f of files) for (const l of lines(f)) {
      const t = code(l.text);
      if (/^\s*box\b/.test(t) && /\s(align-items|justify-content)=/.test(t) && !/display="(flex|grid)"/.test(t)) bad.push(`${f}:${l.n}`);
    }
    expect(bad).toEqual([]);
  });
  test('X4 the loops this change re-keyed are keyed by what the record keeps', () => {
    expect(read('radio.contract')).toContain('for r, i in pfront.routes.slice(0, 6) key=r');
    expect(read('reader.contract')).toContain('for cell in r.cells key=cell.id');
    expect(read('reader.contract')).toContain('for w, i in bars key=w');
    const bad: string[] = [];
    for (const f of ['radio.contract', 'reader.contract']) for (const l of lines(f)) {
      const m = /^\s*for (\w+), (\w+) in .* key=(\w+)\s*$/.exec(code(l.text));
      if (m && m[3] === m[2]) bad.push(`${f}:${l.n}`);
    }
    expect(bad).toEqual([]);
  });
  test('X5 an action reads the value it means: `let` binds it before the assignment', () => {
    const body = (f: string, name: string): string => { const all = read(f).split('\n'); const out: string[] = []; for (const l of all.slice(all.findIndex((x) => x.startsWith(`  action ${name}`)) + 1)) { if (/^    /.test(l) || l.trim() === '') out.push(l); else break; } return out.join('\n'); };
    expect(body('members-stack.contract', 'openPage')).toContain('let waitFor =');
    expect(body('members-stack.contract', 'openPage')).not.toMatch(/\n    if awaiting != ""/);       // the file open asks fileResolve by the value just chosen
    expect(body('members-reader.contract', 'readerAxisJump')).toContain('let goTitle =');
    expect(body('members-imported.contract', 'ldGo')).toContain('importedPlace(address, secNext, -1)');
    expect(body('members-content.contract', 'ctlGo')).toContain('importedPlace(pg.top, secNext, -1)');
    expect(body('members-content.contract', 'ctlStep')).toContain('importedPlace(pg.top, secNext, -1)');
    expect(body('members-content.contract', 'edInput')).toContain('textureEdit(edFor, value, was)');   // the base text is the draft BEFORE the keystroke, on purpose
    expect(body('members-notebook.contract', 'contentKick')).toContain('contentSync(`${csKey}|${runNext}`)');
    expect(body('members-bar.contract', 'speedMove')).toContain('max(speedWas + dx');
    expect(body('account.contract', 'emailSubmit').match(/sivTick = tickNext/g)?.length).toBe(2);
  });
  test('X6 a block carries its own citation rows from the start, none until the document joins them', () => {
    expect(block('b1', 'p').citeRows).toEqual([]);
    expect(read('reader.contract')).toContain('derive openHere = b.citeRows.filter(');
    expect(read('reader.contract')).not.toMatch(/derive openHere = rdoc\.cites/);
  });
});
