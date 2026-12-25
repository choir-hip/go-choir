// Test-only EPUB/ZIP fixture builder (not imported by the app).
import { deflateRawSync } from 'node:zlib';
const enc = (s: string): Uint8Array => new TextEncoder().encode(s);
let crcTable: Uint32Array | null = null;
export function crc32(data: Uint8Array): number {
  if (!crcTable) {
    crcTable = new Uint32Array(256);
    for (let n = 0; n < 256; n++) {
      let c = n;
      for (let k = 0; k < 8; k++) c = (c & 1) !== 0 ? (0xedb88320 ^ (c >>> 1)) >>> 0 : c >>> 1;
      crcTable[n] = c >>> 0;
    }
  }
  let c = 0xffffffff;
  for (const b of data) c = (crcTable[(c ^ b) & 0xff] ^ (c >>> 8)) >>> 0;
  return (c ^ 0xffffffff) >>> 0;
}
export type ZipIn = { name: string; data: Uint8Array | string; method?: number; flags?: number; declaredSize?: number; crc?: number; badLocal?: boolean };
export function makeZip(entries: ZipIn[]): Uint8Array {
  const parts: Uint8Array[] = [], central: Uint8Array[] = [];
  let offset = 0;
  const u16 = (n: number) => new Uint8Array([n & 255, (n >>> 8) & 255]);
  const u32 = (n: number) => new Uint8Array([n & 255, (n >>> 8) & 255, (n >>> 16) & 255, (n >>> 24) & 255]);
  const concat = (xs: Uint8Array[]) => { const out = new Uint8Array(xs.reduce((n, x) => n + x.length, 0)); let o = 0; for (const x of xs) { out.set(x, o); o += x.length; } return out; };
  for (const e of entries) {
    const raw = typeof e.data === 'string' ? enc(e.data) : e.data;
    const method = e.method ?? 8;
    const compressed = method === 8 ? new Uint8Array(deflateRawSync(raw)) : raw;
    const name = enc(e.name), crc = e.crc ?? crc32(raw), size = e.declaredSize ?? raw.length, flags = e.flags ?? 0x800;
    const local = concat([
      e.badLocal ? u32(0xdeadbeef) : u32(0x04034b50), u16(20), u16(flags), u16(method), u16(0), u16(0),
      u32(crc), u32(compressed.length), u32(size), u16(name.length), u16(0), name, compressed,
    ]);
    parts.push(local);
    central.push(concat([
      u32(0x02014b50), u16(20), u16(20), u16(flags), u16(method), u16(0), u16(0),
      u32(crc), u32(compressed.length), u32(size), u16(name.length), u16(0), u16(0), u16(0), u16(0), u32(0), u32(offset), name,
    ]));
    offset += local.length;
  }
  const cd = concat(central);
  const eocd = concat([u32(0x06054b50), u16(0), u16(0), u16(entries.length), u16(entries.length), u32(cd.length), u32(offset), u16(0)]);
  return concat([...parts, cd, eocd]);
}
export const PNG = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 13, 73, 72, 68, 82, 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 31, 21, 196, 137, 0, 0, 0, 10, 73, 68, 65, 84, 120, 156, 99, 0, 1, 0, 0, 5, 0, 1, 13, 10, 45, 180, 0, 0, 0, 0, 73, 69, 78, 68, 174, 66, 96, 130]);
export type BookChapter = { id: string; file: string; xhtml: string; href?: string; missing?: boolean };
export function book(over: { chapters?: BookChapter[]; extra?: ZipIn[]; nav?: string; opf?: string; container?: boolean; encryption?: string } = {}): Uint8Array {
  const chapters = over.chapters ?? [
    { id: 'c1', file: 'ch1.xhtml', xhtml: '<html><head><title>One</title></head><body><h1>One</h1><p>The <em>lantern</em> was lit.</p><p>The harbour at dawn.</p></body></html>' },
    { id: 'c2', file: 'ch2.xhtml', xhtml: '<html><head><title>Two</title></head><body><h1>Two</h1><p>Quoted words here.</p></body></html>' },
  ];
  const items = chapters.map((c) => `<item id="${c.id}" href="${c.href ?? c.file}" media-type="application/xhtml+xml"/>`).join('');
  const spine = chapters.map((c) => `<itemref idref="${c.id}"/>`).join('');
  const manifest = items + '<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>';
  const opf = over.opf ?? `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>A Test Book</dc:title><dc:creator>Ada Writer</dc:creator><dc:language>en</dc:language></metadata><manifest>${manifest}</manifest><spine>${spine}</spine></package>`;
  const nav = over.nav ?? `<html xmlns:epub="http://www.idpf.org/2007/ops"><body><nav epub:type="toc"><ol><li><a href="ch1.xhtml">First Chapter</a></li><li><a href="ch2.xhtml#part">Second Chapter</a></li></ol></nav></body></html>`;
  const entries: ZipIn[] = [
    { name: 'mimetype', data: 'application/epub+zip', method: 0 },
    ...(over.container === false ? [] : [{ name: 'META-INF/container.xml', data: '<?xml version="1.0"?><container><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>' }]),
    { name: 'OEBPS/content.opf', data: opf },
    { name: 'OEBPS/nav.xhtml', data: nav },
    ...(over.encryption ? [{ name: 'META-INF/encryption.xml', data: over.encryption }] : []),
    ...chapters.filter((c) => c.missing !== true).map((c) => ({ name: 'OEBPS/' + (c.href ?? c.file), data: c.xhtml })),
    ...(over.extra ?? []),
  ];
  return makeZip(entries);
}
