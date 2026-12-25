// The EPUB archive reader (epub.ts) under bun test. The failure list, written before the code:
//  E1 not a ZIP, truncated, corrupt deflate, wrong CRC, missing/wrong local header: a typed EpubError with one plain sentence, never a crash or out-of-bounds read.
//  E2 encryption.xml naming a DRM method refuses as protected; only the two font-obfuscation algorithms are allowed; an EncryptedData without a method is protected too.
//  E3 a ZIP64 marker, an encrypted entry, a method other than stored/deflate, more than 5000 entries, an entry over 32 MB, or declared uncompressed data over the total bound:
//     a plain too-large/unsupported message. An entry that inflates past its declared size is stopped while inflating.
//  E4 archive entries with "..", a leading "/" or backslash traversal are never looked up; an image href that climbs above the root, an absolute/scheme/remote URL
//     or a non-raster type is refused (no remote load, no SVG/script), while a "../images/x.png" inside the root resolves.
//  E5 chapters come from the OPF spine in order; titles come from the EPUB 3 nav toc or the EPUB 2 NCX, then the chapter heading, then <title>, then "Chapter N";
//     a nav document is not a chapter; an empty spine or missing package is an error and a missing chapter is skipped with the rest readable.
//  E6 scripts, styles, SVG and MathML content never becomes text; entities decode; headings, paragraphs, quotes, list items, code, rules and breaks become blocks;
//     malformed XHTML keeps the blocks read.
//  E7 a safe raster <img> in XHTML becomes an image block naming its archive path and its bytes are loaded once into images (PNG/JPEG/GIF/WebP only);
//     missing or refused images leave the alt text as a paragraph instead of a block with bytes.
//  E8 only referenced images are inflated; more than the image count/byte bounds refuses the book with a plain message; duplicate references share one entry.
//  E9 at most 400 chapters are read; a book with no blocks in its chapters yields no chapters.
import { describe, expect, test } from 'bun:test';
import { EpubError, MAX_BLOCKS, MAX_ENTRIES, MAX_ENTRY_BYTES, MAX_META_BYTES, MAX_TOTAL_BYTES, parseEpub } from './epub.ts';
import { PNG, book, makeZip } from './test-epub.ts';
const enc = (s: string): Uint8Array => new TextEncoder().encode(s);

describe('E1 ZIP and corruption errors', () => {
  test('not a ZIP, empty and truncated files give one plain sentence', async () => {
    for (const data of [new Uint8Array(), enc('not a zip'), enc('PK\u0003\u0004 short')]) {
      await expect(parseEpub(data)).rejects.toBeInstanceOf(EpubError);
      const e = await parseEpub(data).catch((x) => x);
      expect(e.message).toMatch(/e-book/i);
    }
  });
  test('a corrupted deflate stream, wrong CRC, bad local header and truncated archive are errors, never garble', async () => {
    // flip a byte inside the compressed content.opf entry that the reader must open
    const zip = book();
    const at = new TextDecoder().decode(zip).indexOf('OEBPS/content.opf');
    expect(at).toBeGreaterThan(0);
    const entryStart = at - 5;                 // local header name field begins shortly before the OPF name
    const nameLen = 30;                        // local header fixed length
    const nameOffset = zip.findIndex((_, i) => zip[i] === 0x4f && new TextDecoder().decode(zip.subarray(i, i + 16)) === 'OEBPS/content.opf');
    const local = nameOffset - 30;
    const nl = zip[local + 26] | (zip[local + 27] << 8), el = zip[local + 28] | (zip[local + 29] << 8);
    const dataAt = local + 30 + nl + el;
    const corrupted = zip.slice(); corrupted[dataAt + 2] ^= 0xff;
    await expect(parseEpub(corrupted)).rejects.toBeInstanceOf(EpubError);
    const wrongCrc = makeZip([{ name: 'mimetype', data: 'application/epub+zip', method: 0 }, { name: 'META-INF/container.xml', data: 'x', method: 0, crc: 123 }]);
    await expect(parseEpub(wrongCrc)).rejects.toBeInstanceOf(EpubError);
    const badLocal = makeZip([{ name: 'mimetype', data: 'x', method: 0 }, { name: 'META-INF/container.xml', data: 'x', method: 0, badLocal: true }]);
    await expect(parseEpub(badLocal)).rejects.toBeInstanceOf(EpubError);
    const truncated = zip.slice(0, 30);
    await expect(parseEpub(truncated)).rejects.toBeInstanceOf(EpubError);
    expect(entryStart).toBeGreaterThan(0); expect(nameLen).toBeGreaterThan(0);
  });
});

describe('E2 and E3 bounded and protected archives', () => {
  test('DRM encryption refuses; font obfuscation alone is allowed', async () => {
    const drm = book({ encryption: '<encryption><EncryptedData><EncryptionMethod Algorithm="http://www.w3.org/2001/04/xmlenc#aes256-cbc"/></EncryptedData></encryption>' });
    await expect(parseEpub(drm)).rejects.toThrow(/protected/i);
    const font = book({ encryption: '<encryption><EncryptedData><EncryptionMethod Algorithm="http://www.idpf.org/2008/embedding"/></EncryptedData></encryption>' });
    const b = await parseEpub(font);
    expect(b.chapters.length).toBe(2);
    const unparsed = book({ encryption: '<encryption><EncryptedData/></encryption>' });
    await expect(parseEpub(unparsed)).rejects.toThrow(/protected/i);
  });
  test('encrypted entries, unknown methods, ZIP64 markers, too many entries and oversized entries have plain refusals', async () => {
    const encrypted = book({ extra: [] });
    // mark the first local/central entry encrypted (flags bit 0) by building directly
    const encZip = makeZip([{ name: 'mimetype', data: 'x', method: 0 }, { name: 'META-INF/container.xml', data: 'x', flags: 1 }]);
    await expect(parseEpub(encZip)).rejects.toThrow(/encrypted/i);
    const weird = makeZip([{ name: 'mimetype', data: 'x', method: 0 }, { name: 'META-INF/container.xml', data: 'x', method: 99 }]);
    await expect(parseEpub(weird)).rejects.toThrow(/compression/i);
    const many = makeZip(Array.from({ length: MAX_ENTRIES + 1 }, (_, i) => ({ name: `f${i}`, data: 'x', method: 0 })));
    await expect(parseEpub(many)).rejects.toThrow(/too large|too many/i);
    const huge = makeZip([{ name: 'mimetype', data: 'x', method: 0 }, { name: 'META-INF/container.xml', data: 'x', declaredSize: MAX_ENTRY_BYTES + 1 }]);
    await expect(parseEpub(huge)).rejects.toThrow(/too large/i);
    const total = makeZip([
      { name: 'mimetype', data: 'x', method: 0, declaredSize: MAX_ENTRY_BYTES },
      { name: 'META-INF/container.xml', data: 'x', method: 0, declaredSize: MAX_ENTRY_BYTES },
      { name: 'z', data: 'x', method: 0, declaredSize: MAX_TOTAL_BYTES },
    ]);
    await expect(parseEpub(total)).rejects.toThrow(/too large/i);
    const bomb = makeZip([
      { name: 'mimetype', data: 'application/epub+zip', method: 0 },
      { name: 'META-INF/container.xml', data: '<?xml version="1.0"?><container><rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>' },
      { name: 'OEBPS/content.opf', data: 'a'.repeat(2_000_000), method: 8, declaredSize: 64 },
    ]);
    await expect(parseEpub(bomb)).rejects.toThrow(/inflates past/i);
    expect(encrypted.length).toBeGreaterThan(0);
  });
});

describe('E4 to E8 chapters, content and pictures', () => {
  test('chapters follow the spine, carry nav toc titles, and skip a nav document and missing chapter', async () => {
    const b = await parseEpub(book());
    expect(b.title).toBe('A Test Book'); expect(b.author).toBe('Ada Writer'); expect(b.language).toBe('en');
    expect(b.chapters.map((c) => [c.id, c.title])).toEqual([['c1', 'First Chapter'], ['c2', 'Second Chapter']]);
    expect(b.chapters[0].blocks.map((x) => `${x.kind}:${x.text}`)).toEqual(['heading:One', 'paragraph:The lantern was lit.', 'paragraph:The harbour at dawn.']);
    expect(b.chapters[1].blocks.map((x) => x.text)).toEqual(['Two', 'Quoted words here.']);
    const missing = book({ chapters: [
      { id: 'c1', file: 'missing.xhtml', xhtml: '<body><p>x</p></body>', missing: true },
      { id: 'c2', file: 'ch2.xhtml', xhtml: '<body><p>Here.</p></body>' },
    ], nav: '<nav epub:type="toc"><a href="ch2.xhtml">Only</a></nav>' });
    const m = await parseEpub(missing);
    expect(m.chapters.length).toBe(1); expect(m.chapters[0].title).toBe('Only'); expect(m.warnings.length).toBeGreaterThan(0);
    const noContainer = book({ container: false });
    await expect(parseEpub(noContainer)).rejects.toThrow(/missing|incomplete/i);
    await expect(parseEpub(book({ opf: '<package><manifest></manifest><spine></spine></package>' }))).rejects.toThrow(/incomplete|reading order/i);
  });
  test('EPUB 2 NCX titles are read too', async () => {
    const ncx = '<ncx><navMap><navPoint id="p1"><navLabel><text>Opening</text></navLabel><content src="ch1.xhtml"/></navPoint><navPoint id="p2"><navLabel><text>Close</text></navLabel><content src="ch2.xhtml#x"/></navPoint></navMap></ncx>';
    const b = await parseEpub(book({
      extra: [{ name: 'OEBPS/toc.ncx', data: ncx }],
      opf: '<package><metadata><title>N</title></metadata><manifest><item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/><item id="c2" href="ch2.xhtml" media-type="application/xhtml+xml"/><item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/></manifest><spine toc="ncx"><itemref idref="c1"/><itemref idref="c2"/></spine></package>',
    }));
    expect(b.chapters.map((c) => c.title)).toEqual(['Opening', 'Close']);
  });
  test('scripts, styles, SVG, MathML and remote links never become text; entities and block kinds survive malformed XHTML', async () => {
    const xhtml = '<html><head><title>T</title><script>alert("boom")</script><style>p{color:red}</style></head><body><h2>Head &amp; Tail</h2><p>One <em>two</em> <strong>three</strong> &nbsp; <em>four</em><br/>five &mdash; six</p><blockquote>Quoted.</blockquote><ul><li>Apples</li><li>Pears</li></ul><ol><li>First</li></ol><pre>  a\n  b</pre><hr/><svg><text>SVG words</text></svg><math><mi>x</mi></math><p>After <b>bold</b></p></body></html>';
    const b = await parseEpub(book({ chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml }], nav: '<nav epub:type="toc"><a href="ch1.xhtml">T</a></nav>' }));
    const blocks = b.chapters[0].blocks;
    expect(blocks.map((x) => x.kind)).toContain('heading'); expect(blocks.map((x) => x.kind)).toContain('quote');
    expect(blocks.map((x) => x.kind)).toContain('item'); expect(blocks.map((x) => x.kind)).toContain('code');
    const text = blocks.map((x) => x.text).join('\n');
    expect(text).not.toContain('alert'); expect(text).not.toContain('color:red'); expect(text).not.toContain('SVG words');
    expect(blocks.some((b) => b.text === 'x')).toBe(false);
    expect(text).toContain('Head & Tail'); expect(text).toContain('One two three four'); expect(text).toContain('five — six');
    expect(blocks.filter((x) => x.kind === 'item').map((x) => x.marker + x.text)).toEqual(['• Apples', '• Pears', '1. First']);
    expect(blocks.find((x) => x.kind === 'code')?.text).toContain('a');
    const malformed = await parseEpub(book({ chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><p>Before <b>unclosed</p><p>After</p></body>' }], nav: '<nav epub:type="toc"><a href="ch1.xhtml">M</a></nav>' }));
    expect(malformed.chapters[0].blocks.map((x) => x.text).join(' ')).toContain('Before');
    expect(malformed.chapters[0].blocks.map((x) => x.text).join(' ')).toContain('After');
  });
  test('a local raster picture becomes an image block and bytes load once; remote, SVG, data and traversal are refused', async () => {
    const xhtml = `<body><h1>Pics</h1><p>Before</p><img src="../images/Pic%201.png" alt="A lamp"/><img src="../images/Pic%201.png" alt="again"/><img src="https://evil.example/x.png" alt="remote"/><img src="//evil.example/y.png" alt="scheme"/><img src="data:image/png;base64,AAAA" alt="data"/><img src="../../../secret.png" alt="escape"/><img src="../images/evil.svg" alt="vector"/><p>After</p></body>`;
    const b = await parseEpub(book({
      chapters: [{ id: 'c1', file: 'chapters/ch1.xhtml', xhtml }],
      nav: '<nav epub:type="toc"><a href="chapters/ch1.xhtml">Pics</a></nav>',
      extra: [
        { name: 'OEBPS/images/Pic 1.png', data: PNG },
        { name: 'OEBPS/images/evil.svg', data: '<svg><script>alert(1)</script></svg>' },
        { name: 'secret.png', data: PNG },
        { name: '../escape.png', data: PNG },
      ],
    }));
    const blocks = b.chapters[0].blocks;
    const images = blocks.filter((x) => x.kind === 'image');
    expect(images.map((x) => x.image)).toEqual(['OEBPS/images/Pic 1.png', 'OEBPS/images/Pic 1.png']);
    expect(images[0].text).toBe('A lamp');
    expect(Object.keys(b.images)).toEqual(['OEBPS/images/Pic 1.png']);
    expect(b.images['OEBPS/images/Pic 1.png'].mime).toBe('image/png');
    expect(Array.from(b.images['OEBPS/images/Pic 1.png'].bytes)).toEqual(Array.from(PNG));
    const fallback = blocks.filter((x) => x.kind === 'paragraph').map((x) => x.text).join('\n');
    expect(fallback).toContain('[image: remote]'); expect(fallback).toContain('[image: escape]'); expect(fallback).toContain('[image: vector]');
    expect(b.chapters[0].blocks.map((x) => x.text).join(' ')).not.toContain('alert');
  });
  test('only referenced images are loaded and the image bounds refuse with a plain message', async () => {
    const extra = [{ name: 'OEBPS/images/unused.png', data: PNG }, { name: 'OEBPS/images/pic.png', data: PNG }];
    const b = await parseEpub(book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><img src="images/pic.png" alt="x"/></body>' }],
      nav: '<nav epub:type="toc"><a href="ch1.xhtml">Pic</a></nav>',
      extra,
    }));
    expect(Object.keys(b.images)).toEqual(['OEBPS/images/pic.png']);
    const huge = PNG.slice(); // declared size over the entry bound for a referenced image
    const big = book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><img src="images/big.png" alt="x"/></body>' }],
      nav: '<nav epub:type="toc"><a href="ch1.xhtml">Big</a></nav>',
      extra: [{ name: 'OEBPS/images/big.png', data: huge, method: 0, declaredSize: MAX_ENTRY_BYTES + 1 }],
    });
    await expect(parseEpub(big)).rejects.toThrow(/too large/i);
    expect(huge.length).toBe(PNG.length);
  });
  test('at most 400 chapters are read; a book whose chapters have no blocks has none', async () => {
    const chapters = Array.from({ length: 405 }, (_, i) => ({ id: `c${i}`, file: `c${i}.xhtml`, xhtml: i < 400 ? `<body><p>${i}</p></body>` : '<body></body>' }));
    const big = book({ chapters, nav: '<nav epub:type="toc"><a href="c0.xhtml">0</a></nav>', opf: undefined });
    const parsed = await parseEpub(big);
    expect(parsed.chapters.length).toBe(400);
    const empty = await parseEpub(book({ chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><script>x</script></body>' }], nav: '<nav epub:type="toc"><a href="ch1.xhtml">E</a></nav>' }));
    expect(empty.chapters.length).toBe(0);
  });
});

describe('E10 and E11 hostile EPUB bounds and linear XML scanning', () => {
  test('E10 repeated spine entries are deduplicated, block cap and metadata byte cap refuse', async () => {
    const ch = `<body>${'<p>line</p>'.repeat(500)}</body>`;
    const spine = '<itemref idref="c1"/>'.repeat(400);
    const opf = `<package><metadata><title>Dup</title></metadata><manifest><item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine>${spine}</spine></package>`;
    const start = Date.now();
    const dup = await parseEpub(book({ chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: ch }], opf }));
    expect(Date.now() - start).toBeLessThan(1500);
    expect(dup.chapters.length).toBe(1);
    expect(dup.chapters[0].blocks.length).toBe(500);

    const tooManyBlocks = `<body>${'<p>x</p>'.repeat(MAX_BLOCKS + 5)}</body>`;
    await expect(parseEpub(book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: tooManyBlocks }],
      nav: '<nav epub:type="toc"><a href="ch1.xhtml">Big</a></nav>',
    }))).rejects.toThrow(/too large|too many/i);

    const bigOpf = makeZip([
      { name: 'mimetype', data: 'application/epub+zip', method: 0 },
      { name: 'META-INF/container.xml', data: '<?xml version="1.0"?><container><rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>' },
      { name: 'OEBPS/content.opf', data: 'x', method: 0, declaredSize: MAX_META_BYTES + 1 },
    ]);
    await expect(parseEpub(bigOpf)).rejects.toThrow(/too large/i);
  });

  test('E11 unclosed comments, scripts, dc:title, and items parse linearly without hanging', async () => {
    const cases: [string, Uint8Array][] = [
      ['50k unclosed <!--', book({ chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: `<body><p>ok</p>${'<!--'.repeat(50_000)}</body>` }] })],
      ['30k unclosed <script>', book({ chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: `<body><p>ok</p>${'<script>'.repeat(30_000)}</body>` }] })],
      ['50k unclosed <dc:title>', book({
        chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><p>ok</p></body>' }],
        opf: `<package><metadata>${'<dc:title>'.repeat(50_000)}</metadata><manifest><item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>`,
      })],
      ['50k unclosed <item ', book({
        chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><p>ok</p></body>' }],
        opf: `<package><metadata><title>t</title></metadata><manifest><item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/>${'<item '.repeat(50_000)}</manifest><spine><itemref idref="c1"/></spine></package>`,
      })],
    ];
    for (const [label, data] of cases) {
      const t0 = Date.now();
      const b = await parseEpub(data);
      const ms = Date.now() - t0;
      expect(ms, `${label} took ${ms}ms`).toBeLessThan(1500);
      expect(b.chapters.length).toBe(1);
    }
  });

  test('E11 prefixed/nested skipped tags, script comments, attr quotes, CDATA, and prototype entities behave cleanly', async () => {
    const xhtml = [
      '<body>',
      '<h:script>secret-prefixed</h:script>',
      '<svg><svg><text>nested-a</text></svg><text>nested-b</text></svg>',
      '<script>var a="<!--"</script>',
      '<p>Kept</p>',
      '<p title="<script">Kept2</p>',
      '<p><![CDATA[raw <text>]]></p>',
      '<p>Proto: &constructor; &toString; end</p>',
      '</body>',
    ].join('');
    const b = await parseEpub(book({ chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml }], nav: '<nav epub:type="toc"><a href="ch1.xhtml">Clean</a></nav>' }));
    const text = b.chapters[0].blocks.map((x) => x.text).join('\n');
    expect(text).not.toContain('secret-prefixed');
    expect(text).not.toContain('nested-a');
    expect(text).not.toContain('nested-b');
    expect(text).not.toContain('var a=');
    expect(text).not.toContain(']]>');
    expect(text).not.toContain('function Object');
    expect(text).not.toContain('function toString');
    expect(text).toContain('Kept');
    expect(text).toContain('Kept2');
    expect(text).toContain('raw <text>');
  });

  test('E11 full-scale hostile skip tags, inline builders, nav dedup/cap, navLabel cap, and case-aliased spine parse fast', async () => {
    const timed = async (label: string, data: Uint8Array): Promise<Awaited<ReturnType<typeof parseEpub>>> => {
      const t0 = Date.now();
      const res = await parseEpub(data);
      const ms = Date.now() - t0;
      expect(ms, `${label} took ${ms}ms`).toBeLessThan(1500);
      return res;
    };

    // (a) 100k <svg> then 100k </math>
    const bSvg = await timed('100k <svg> + 100k </math>', book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: `<body><p>before</p>${'<svg>'.repeat(100_000)}${'</math>'.repeat(100_000)}<p>inside-unclosed-svg</p></body>` }],
    }));
    expect(bSvg.chapters[0].blocks.map((x) => x.text)).toEqual(['before']);

    // (b) 100k a<br/> in one paragraph
    const bBr = await timed('100k a<br/>', book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: `<body><p>${'a<br/>'.repeat(100_000)}</p></body>` }],
    }));
    expect(bBr.chapters[0].blocks.length).toBe(1);
    expect(bBr.chapters[0].blocks[0].text.startsWith('a a')).toBe(true);

    // (b) 100k <td>a
    const bTd = await timed('100k <td>a', book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: `<body><table><tr>${'<td>a'.repeat(100_000)}</tr></table></body>` }],
    }));
    expect(bTd.chapters[0].blocks.length).toBe(1);
    expect(bTd.chapters[0].blocks[0].text.startsWith('a | a')).toBe(true);

    // (b) 100k unresolved <img alt="x"/> hits MAX_IMG_TAGS quickly
    const tImg = Date.now();
    await expect(parseEpub(book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: `<body><p>${'<img alt="x"/>'.repeat(100_000)}</p></body>` }],
    }))).rejects.toThrow(/too large/i);
    expect(Date.now() - tImg).toBeLessThan(1500);

    // (c) 200 manifest items pointing at one nav file
    const navItems = Array.from({ length: 200 }, (_, i) => `<item id="n${i}" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>`).join('');
    const bNavDedup = await timed('200 nav manifest aliases', book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><p>ok</p></body>' }],
      nav: '<nav epub:type="toc"><a href="ch1.xhtml">Only Once</a></nav>',
      opf: `<package><metadata><title>t</title></metadata><manifest>${navItems}<item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>`,
    }));
    expect(bNavDedup.chapters[0].title).toBe('Only Once');

    // (c) distinct TOC files whose combined size exceeds MAX_META_BYTES must throw tooLarge
    const navA = '<nav epub:type="toc"><a href="ch1.xhtml">A</a></nav>' + ' '.repeat(1_200_000);
    const navB = '<nav epub:type="toc"><a href="ch1.xhtml">B</a></nav>' + ' '.repeat(1_200_000);
    const bigToc = makeZip([
      { name: 'mimetype', data: 'application/epub+zip', method: 0 },
      { name: 'META-INF/container.xml', data: '<container><rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>' },
      { name: 'OEBPS/content.opf', data: '<package><metadata><title>t</title></metadata><manifest><item id="n1" href="nav1.xhtml" media-type="application/xhtml+xml" properties="nav"/><item id="n2" href="nav2.xhtml" media-type="application/xhtml+xml" properties="nav"/><item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>' },
      { name: 'OEBPS/nav1.xhtml', data: navA },
      { name: 'OEBPS/nav2.xhtml', data: navB },
      { name: 'OEBPS/ch1.xhtml', data: '<body><p>ok</p></body>' },
    ]);
    await expect(parseEpub(bigToc)).rejects.toThrow(/too large/i);

    // (d) 1 MB navLabel followed by 1,000 <content> elements
    const bigLabel = 'L'.repeat(1_000_000);
    const contents = '<content src="ch1.xhtml"/>'.repeat(1_000);
    const bNcx = await timed('1MB navLabel + 1000 content', makeZip([
      { name: 'mimetype', data: 'application/epub+zip', method: 0 },
      { name: 'META-INF/container.xml', data: '<container><rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>' },
      { name: 'OEBPS/content.opf', data: '<package><metadata><title>t</title></metadata><manifest><item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/><item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>' },
      { name: 'OEBPS/toc.ncx', data: `<ncx><navMap><navPoint><navLabel><text>${bigLabel}</text></navLabel>${contents}</navPoint></navMap></ncx>` },
      { name: 'OEBPS/ch1.xhtml', data: '<body><p>ok</p></body>' },
    ]));
    expect(bNcx.chapters[0].title.length).toBe(1024);

    // Case-aliased spine entries resolving to the same ZipEntry are parsed once
    const bAlias = await timed('case-aliased spine', book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><p>once</p></body>' }],
      opf: '<package><metadata><title>t</title></metadata><manifest><item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/><item id="c2" href="CH1.XHTML" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/><itemref idref="c2"/></spine></package>',
    }));
    expect(bAlias.chapters.length).toBe(1);
    expect(bAlias.chapters[0].blocks.map((x) => x.text)).toEqual(['once']);
  });

  test('E11 B1 cross-reference amplification caps, memoization, and NIT 1 findRawClose work cleanly', async () => {
    const timed = async (label: string, data: Uint8Array): Promise<Awaited<ReturnType<typeof parseEpub>>> => {
      const t0 = Date.now();
      const res = await parseEpub(data);
      const ms = Date.now() - t0;
      expect(ms, `${label} took ${ms}ms`).toBeLessThan(1500);
      return res;
    };

    // B1(1): 500 KB properties attribute + 8,000 itemrefs
    const bigProps = 'x '.repeat(250_000);
    const refs8k = '<itemref idref="c1"/>'.repeat(8_000);
    const bProps = await timed('500KB properties + 8k itemrefs', book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><p>ok</p></body>' }],
      opf: `<package><metadata><title>t</title></metadata><manifest><item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml" properties="${bigProps}"/></manifest><spine>${refs8k}</spine></package>`,
    }));
    expect(bProps.chapters.length).toBe(1);

    // B1(2): 500 KB href attribute + 2,000 itemrefs (rejected cleanly, never truncated to a valid chapter)
    const bigHref = 'a'.repeat(500_000) + '.xhtml';
    const refs2k = '<itemref idref="bad"/>'.repeat(2_000);
    const bHref = await timed('500KB href + 2k itemrefs', book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><p>ok</p></body>' }],
      opf: `<package><metadata><title>t</title></metadata><manifest><item id="c1" href="ch1.xhtml" media-type="application/xhtml+xml"/><item id="bad" href="${bigHref}" media-type="application/xhtml+xml"/></manifest><spine>${refs2k}<itemref idref="c1"/></spine></package>`,
    }));
    expect(bHref.chapters.map((c) => c.id)).toEqual(['c1']);
    expect(bHref.warnings.length).toBe(0);

    // B1(3a): 60 KB ZIP entry path rejected by safeName without hanging
    const tLong = Date.now();
    const longName = 'd/'.repeat(30_000) + 'ch1.xhtml';
    const longZip = makeZip([
      { name: 'mimetype', data: 'application/epub+zip', method: 0 },
      { name: 'META-INF/container.xml', data: '<container><rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>' },
      { name: 'OEBPS/content.opf', data: `<package><metadata><title>t</title></metadata><manifest><item id="c1" href="${longName}" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>` },
      { name: 'OEBPS/' + longName, data: '<body><p>nope</p></body>' },
    ]);
    await expect(parseEpub(longZip)).rejects.toThrow(/missing/i);
    expect(Date.now() - tLong).toBeLessThan(500);

    // B1(3b): 900-char valid deep chapter path + 10,000 unresolved <img> tags
    const deepDir = 'd/'.repeat(450);
    const deepChap = `OEBPS/${deepDir}ch1.xhtml`;
    const tenKImgs = '<img src="missing.png" alt="x"/>'.repeat(10_000);
    const bDeepImg = await timed('deep chapter + 10k imgs', makeZip([
      { name: 'mimetype', data: 'application/epub+zip', method: 0 },
      { name: 'META-INF/container.xml', data: '<container><rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>' },
      { name: 'OEBPS/content.opf', data: `<package><metadata><title>t</title></metadata><manifest><item id="c1" href="${deepDir}ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>` },
      { name: deepChap, data: `<body><p>${tenKImgs}</p></body>` },
    ]));
    expect(bDeepImg.chapters.length).toBe(1);

    // B1(4): 900-char valid deep nav/NCX paths + 10,000 anchors + 10,000 NCX <content>
    const deepNav = `OEBPS/${deepDir}nav.xhtml`;
    const deepNcx = `OEBPS/${deepDir}toc.ncx`;
    const tenKAnchors = '<a href="ch1.xhtml">Title</a>'.repeat(10_000);
    const tenKContents = '<content src="ch1.xhtml"/>'.repeat(10_000);
    const bDeepToc = await timed('deep nav/ncx + 10k anchors/contents', makeZip([
      { name: 'mimetype', data: 'application/epub+zip', method: 0 },
      { name: 'META-INF/container.xml', data: '<container><rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>' },
      { name: 'OEBPS/content.opf', data: `<package><metadata><title>t</title></metadata><manifest><item id="nav" href="${deepDir}nav.xhtml" media-type="application/xhtml+xml" properties="nav"/><item id="ncx" href="${deepDir}toc.ncx" media-type="application/x-dtbncx+xml"/><item id="c1" href="${deepDir}ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c1"/></spine></package>` },
      { name: deepNav, data: `<nav epub:type="toc">${tenKAnchors}</nav>` },
      { name: deepNcx, data: `<ncx><navMap><navPoint><navLabel><text>N</text></navLabel>${tenKContents}</navPoint></navMap></ncx>` },
      { name: deepChap, data: '<body><p>ok</p></body>' },
    ]));
    expect(bDeepToc.chapters[0].title).toBe('Title');

    // NIT 1: findRawClose stops tag name scan at '<' so </x</style> still closes <style>
    const bStyle = await parseEpub(book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><p>a</p><style></x</style><p>b</p></body>' }],
    }));
    expect(bStyle.chapters[0].blocks.map((x) => x.text)).toEqual(['a', 'b']);

    // R1: stray '<' tokens count against MAX_TAGS
    const tStray = Date.now();
    await expect(parseEpub(book({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: `<body>${'<'.repeat(2_000_000)}</body>` }],
    }))).rejects.toThrow(/too large/i);
    expect(Date.now() - tStray).toBeLessThan(1500);

    // N2: duplicate localOffset across central-directory entries is refused
    const overlap = makeZip([
      { name: 'mimetype', data: 'application/epub+zip', method: 0 },
      { name: 'META-INF/container.xml', data: '<container><rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>' },
    ]);
    const dv = new DataView(overlap.buffer, overlap.byteOffset, overlap.byteLength);
    const eocd = overlap.length - 22;
    const cdOff = dv.getUint32(eocd + 16, true);
    const firstNl = dv.getUint16(cdOff + 28, true);
    const firstEl = dv.getUint16(cdOff + 30, true);
    const firstCl = dv.getUint16(cdOff + 32, true);
    const secondCd = cdOff + 46 + firstNl + firstEl + firstCl;
    dv.setUint32(secondCd + 42, dv.getUint32(cdOff + 42, true), true);
    await expect(parseEpub(overlap)).rejects.toThrow(/damaged|overlapping/i);
  });
});
