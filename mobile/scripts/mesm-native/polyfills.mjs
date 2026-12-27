// Minimal browser-global shim for running the unmodified publisher Mesm
// modules in an in-process JavaScriptCore context (iOS/macOS). The network
// and file access stay native: JS asks __mesmReadBase64(path) for bundled or
// verified downloaded bytes only.
if (typeof globalThis.performance === 'undefined') globalThis.performance = { now: () => Date.now() };
if (typeof globalThis.TextEncoder === 'undefined') {
  globalThis.TextEncoder = class {
    encode(str) {
      const out = [];
      for (let i = 0; i < str.length; i++) {
        let c = str.charCodeAt(i);
        if (c >= 0xd800 && c <= 0xdbff && i + 1 < str.length) {
          const d = str.charCodeAt(++i);
          c = 0x10000 + ((c - 0xd800) << 10) + (d - 0xdc00);
        }
        if (c < 0x80) out.push(c);
        else if (c < 0x800) out.push(0xc0 | (c >> 6), 0x80 | (c & 63));
        else if (c < 0x10000) out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 63), 0x80 | (c & 63));
        else out.push(0xf0 | (c >> 18), 0x80 | ((c >> 12) & 63), 0x80 | ((c >> 6) & 63), 0x80 | (c & 63));
      }
      return new Uint8Array(out);
    }
  };
}
if (typeof globalThis.TextDecoder === 'undefined') {
  const decode = (bytes) => {
    const b = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
    let out = '';
    for (let i = 0; i < b.length;) {
      const c = b[i++];
      if (c < 0x80) out += String.fromCharCode(c);
      else if (c < 0xe0) out += String.fromCharCode(((c & 31) << 6) | (b[i++] & 63));
      else if (c < 0xf0) out += String.fromCharCode(((c & 15) << 12) | ((b[i++] & 63) << 6) | (b[i++] & 63));
      else {
        let cp = ((c & 7) << 18) | ((b[i++] & 63) << 12) | ((b[i++] & 63) << 6) | (b[i++] & 63);
        cp -= 0x10000;
        out += String.fromCharCode(0xd800 + (cp >> 10), 0xdc00 + (cp & 1023));
      }
    }
    return out;
  };
  globalThis.TextDecoder = class { constructor() {} decode(bytes) { return decode(bytes); } };
}
if (typeof globalThis.atob === 'undefined') {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
  globalThis.atob = (s) => {
    let out = '', val = 0, bits = 0;
    for (let i = 0; i < s.length; i++) {
      const ch = s.charAt(i);
      if (ch === '=') break;
      const idx = alphabet.indexOf(ch);
      if (idx < 0) continue;
      val = (val << 6) | idx;
      bits += 6;
      if (bits >= 8) { bits -= 8; out += String.fromCharCode((val >> bits) & 255); }
    }
    return out;
  };
  globalThis.btoa = (binary) => {
    let out = '';
    for (let i = 0; i < binary.length; i += 3) {
      const a = binary.charCodeAt(i) & 255;
      const b = i + 1 < binary.length ? binary.charCodeAt(i + 1) & 255 : 0;
      const c = i + 2 < binary.length ? binary.charCodeAt(i + 2) & 255 : 0;
      out += alphabet[a >> 2] + alphabet[((a & 3) << 4) | (b >> 4)];
      out += i + 1 < binary.length ? alphabet[((b & 15) << 2) | (c >> 6)] : '=';
      out += i + 2 < binary.length ? alphabet[c & 63] : '=';
    }
    return out;
  };
}
globalThis.__bytesFromBase64 = function (s) {
  const bin = atob(s);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
};
class MiniURL {
  constructor(input, base) {
    let s = String(input);
    const b = base ? new MiniURL(base) : { href: 'https://mesm.local/', protocol: 'https:', pathname: '/' };
    if (!/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(s)) {
      const bp = b.pathname || '/';
      const dir = bp.endsWith('/') ? bp : bp.slice(0, bp.lastIndexOf('/') + 1);
      s = (b.protocol || 'https:') + '//mesm.local' + (s.startsWith('/') ? s : dir + s);
    }
    const m = /^([a-zA-Z][\w+.-]*:)\/\/([^/]+)(\/.*)?$/.exec(s);
    const proto = m ? m[1] : 'https:';
    const path = m ? (m[3] || '/') : '/';
    const parts = path.split('/');
    const st = [];
    for (const part of parts) {
      if (part === '..') st.pop();
      else if (part !== '.' && part !== '') st.push(part);
    }
    this.protocol = proto;
    this.pathname = '/' + st.join('/') + (path.endsWith('/') && st.length ? '/' : '');
    this.href = proto + '//mesm.local' + this.pathname;
  }
  toString() { return this.href; }
}
globalThis.URL = MiniURL;
globalThis.fetch = async (input) => {
  const u = input && typeof input === 'object' && 'href' in input ? input.href : String(input);
  const path = new MiniURL(u).pathname;
  let b64 = null;
  try { b64 = __mesmReadBase64(path); } catch (e) { b64 = null; }
  if (b64 === null || b64 === undefined || b64 === '') {
    const missing = () => { throw new Error('missing ' + path); };
    return { ok: false, status: 404, arrayBuffer: missing, text: missing, json: missing };
  }
  const bytes = __bytesFromBase64(b64);
  return {
    ok: true,
    status: 200,
    async arrayBuffer() { return bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength); },
    async text() { return new TextDecoder().decode(bytes); },
    async json() { return JSON.parse(new TextDecoder().decode(bytes)); },
  };
};
