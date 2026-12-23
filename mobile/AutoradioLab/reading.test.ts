// Scrollable headings and full-screen reading, source pins (owner, 2026-12-21). The web behaviour is proved in reading.test.contract; the phone's cases are reading-phone.ios-test.contract;
// these pin what that host cannot reach (the Reader, a story page, needs the native page package) and the wiring the bar and Simplex rely on.
// Failure list, written first:
//  S1 paper.contract: the masthead, the section strip and the page-title sit inside `scroll id=paper-${v}`, nothing pinned above it.
//  S2 reader.contract: in the paper branch ReaderHead and the Gzhel axis sit inside `scroll id="reader-scroll"`, as in the other branch.
//  S3 both scrollers tap-toggle (`readingToggle` on the content column) and hide the reveal on a drag (`scrolldragstart=readingScrolled`).
//  S4 bar.contract hides Simplex with readingFullOn and the stack is inert and out of the accessibility tree in full-screen.
//  S6 full-screen reading is the phone's alone: the one mechanism is closed on the web (`inBrowser`), so no tap there hides anything.
//  S5 app.contract wires members-reading.contract, provides its names and draws ReadingChrome above the page and under the bar.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

const lab = import.meta.dir;
const read = (f: string): string => readFileSync(join(lab, f), 'utf8');

describe('S1 the Paper heading scrolls', () => {
  const paper = read('paper.contract');
  const page = paper.slice(paper.indexOf('component PaperPage'));
  const scrollAt = page.indexOf('scroll id=`paper-${v}`');
  test('the nameplate, the date, the ornament and the section strip are after the active pane scroll opens', () => {
    expect(scrollAt).toBeGreaterThan(0);
    for (const needle of ['text "AUTOPAPER"', 'testId="paper-date"', 'MastheadOrnament()', 'testId="paper-axis"']) {
      expect(page.indexOf(needle)).toBeGreaterThan(scrollAt);
    }
  });
  test('nothing of the masthead is above the AxisView', () => {
    const head = page.slice(0, page.indexOf('AxisView('));
    expect(head).not.toContain('AUTOPAPER');
    expect(head).not.toContain('testId="paper-axis"');
  });
});

describe('S2 the story heading scrolls', () => {
  const reader = read('reader.contract');
  const body = reader.slice(reader.indexOf('component ReaderBody'), reader.indexOf('component ReaderMessage'));
  test('ReaderHead and GzhelAxis come after a reader-scroll in the paper branch', () => {
    const plainScroll = '      else\n        scroll id=(address == pg.top ? "reader-scroll" : `reader-scroll-${address}`)';
    const paperBranch = body.slice(body.indexOf('if readerInPaper'), body.indexOf(plainScroll));
    const scrollAt = paperBranch.indexOf('scroll id=(address == pg.top ? "reader-scroll"');
    expect(scrollAt).toBeGreaterThan(0);
    expect(paperBranch.indexOf('ReaderHead(address=address, doc=doc)')).toBeGreaterThan(scrollAt);
    expect(paperBranch.indexOf('GzhelAxis(testId="reader-axis"')).toBeGreaterThan(scrollAt);
  });
  test('and neither is above the AxisView', () => {
    const paperBranch = body.slice(body.indexOf('if readerInPaper'), body.indexOf('AxisView(testId="reader-axis-view"'));
    expect(paperBranch).not.toContain('ReaderHead(');
    expect(paperBranch).not.toContain('GzhelAxis(');
  });
});

describe('S3 tap and scroll wiring', () => {
  test('each scroller toggles on a tap of its content column and hides the reveal on a drag', () => {
    expect(read('paper.contract')).toContain('scrolldragstart=readingScrolled');
    expect(read('paper.contract')).toContain('press=readingToggle');
    const reader = read('reader.contract');
    expect((reader.match(/scrolldragstart=readingScrolled/g) ?? []).length).toBe(2);
    expect((reader.match(/press=readingToggle/g) ?? []).length).toBe(2);
  });
});

describe('S4 the bar and Simplex', () => {
  const bar = read('bar.contract');
  test('Simplex is hidden with the sign-in, the gate and full-screen reading, in sync with the bar', () => {
    expect(bar).toContain('derive simplexHidden = authOpen or gate != "" or readingFullOn');
  });
  test('the stack slides and fades out, is inert and aria-hidden, and a reduced-motion theme does not animate', () => {
    expect(bar).toContain('inert=readingFullOn');
    expect(bar).toContain('aria-hidden=readingFullOn');
    expect(bar).toContain('opacity=(readingFullOn ? 0 : 1)');
    expect(bar).toMatch(/transition=\(still \? "none" : `opacity/);
  });
});

describe('S5 the root wires it', () => {
  const app = read('app.contract');
  test('members file, provided names and the chrome above the page and under the bar', () => {
    expect(app).toContain('members "./members-reading.contract"');
    for (const n of ['readingFull', 'readingFullOn', 'chromeHeadingReveal', 'readingTitle', 'readingToggle', 'readingScrolled']) expect(app).toContain(`    ${n}\n`);
    expect(app.indexOf('ReadingChrome()')).toBeGreaterThan(app.indexOf('PageStage()'));
    expect(app.indexOf('ReadingChrome()')).toBeLessThan(app.indexOf('BarShell()'));
  });
  test('revealed heading is suppressed while a story is revising so it never covers reader-revising', () => {
    const members = read('members-reading.contract');
    expect(members).toContain('derive readingRevealOn = chromeHeadingReveal and readingSurface and readingFull == false and readingAt == readingKey and (readingKind == "paper" or rdoc.revising == false)');
  });
});

describe('S6 full-screen reading is for the phone, never the web', () => {
  const members = read('members-reading.contract');
  test('the reading surface is closed on the web, and every reset and tap goes through it', () => {
    expect(members).toMatch(/derive readingSurface = inBrowser == false and readingKind != ""/);
    expect(members).toContain('derive readingFullOn = readingFull and readingSurface and');
    expect(members).toMatch(/action readingToggle\n\s+if readingSurface\n/);
  });
  test('the web is the only host it is closed on: `inBrowser` is the page platform being "web", so a phone keeps it', () => {
    expect(read('spine.contract')).toMatch(/derive inBrowser = hpg\.platform == "web"/);
    expect((members.match(/inBrowser/g) ?? []).length).toBe(2);        // the comment and the one gate
  });
  test('the web cases tap and expect nothing; the phone cases are kept, out of the web run', () => {
    const cases = (f: string) => read(f).split(/^test /m).slice(1).map((t) => t.slice(1, t.indexOf(' ')));
    expect(cases('reading.test.contract')).toEqual(['R1', 'W1', 'W2']);
    expect(cases('reading-phone.ios-test.contract')).toEqual(['R2', 'R3', 'R4', 'R5', 'R6']);
    for (const t of read('reading.test.contract').split(/^test "W/m).slice(1)) expect(t).toContain('expect state readingFull == false');
  });
});
