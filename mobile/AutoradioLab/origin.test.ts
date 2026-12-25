// G8: the configurable API origin (origin.ts + api.ts apiOrigin()). Failure list:
//  O1 valid http(s) origins normalize (trailing slash stripped); credentialed, path, query, fragment, spaces and
//     non-http(s) schemes are refused.
//  O2 resolveOrigin: valid API_BASE_URL wins; else a valid page origin (choir.news, staging, localhost); else
//     the fallback (choir.news). `null`, file:, capacitor:, exact: and javascript: page origins are refused.
//  O3 apiOrigin()/url()/authedURL() use the page origin on web; native/no-location keeps ORIGIN (choir.news).
//  O4 app.ts keeps the static ORIGIN literal, passkey relying party and `net.fetch ${ORIGIN}` grant intact.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { authedURL, apiOrigin, ORIGIN, url } from './api.ts';
import { configuredOrigin, DEFAULT_ORIGIN, resolveOrigin, validOrigin } from './origin.ts';

function withLocation(origin: string | undefined, run: () => void): void {
  const had = Object.prototype.hasOwnProperty.call(globalThis, 'location');
  const prev = (globalThis as { location?: unknown }).location;
  try {
    if (origin === undefined) delete (globalThis as { location?: unknown }).location;
    else Object.defineProperty(globalThis, 'location', { value: { origin }, configurable: true, writable: true });
    run();
  } finally {
    if (had) Object.defineProperty(globalThis, 'location', { value: prev, configurable: true, writable: true });
    else delete (globalThis as { location?: unknown }).location;
  }
}

describe('validOrigin', () => {
  test('O1 accepts plain http(s) origins and normalizes trailing slashes and default ports', () => {
    expect(validOrigin('https://choir.news')).toBe('https://choir.news');
    expect(validOrigin('https://choir.news/')).toBe('https://choir.news');
    expect(validOrigin('http://localhost:4173')).toBe('http://localhost:4173');
    expect(validOrigin('http://127.0.0.1:8080/')).toBe('http://127.0.0.1:8080');
    expect(validOrigin('https://staging.choir.news:8443')).toBe('https://staging.choir.news:8443');
    expect(validOrigin('HTTPS://Choir.News/')).toBe('https://choir.news');
    expect(validOrigin('https://straight.choir.news')).toBe('https://straight.choir.news');
    expect(validOrigin('https://choir.news:443')).toBe('https://choir.news');
  });
  test('O1 refuses credentials, paths, queries, fragments, spaces, non-http(s) and junk', () => {
    for (const bad of [
      '', ' ', 'null', 'undefined', 'file:///tmp/app', 'capacitor://localhost', 'exact://app',
      '  https://choir.news  ', 'https://choir news', 'https://choir.news\n',
      'javascript:alert(1)', 'data:text/html,hi', 'ftp://choir.news',
      'https://user:pass@choir.news', 'https://user@choir.news', 'https://choir.news/api',
      'https://choir.news?x=1', 'https://choir.news#frag', 'https://choir.news//',
      'https://choir.news\\x', 'https://',
      42, null, undefined, { origin: 'https://choir.news' },
    ]) expect(validOrigin(bad), JSON.stringify(bad)).toBeNull();
  });
});

describe('resolveOrigin', () => {
  test('O2 API_BASE_URL wins when valid; an invalid setting falls through to the page origin', () => {
    expect(resolveOrigin({ envBase: 'https://staging.choir.news/', locationOrigin: 'https://choir.news', fallback: ORIGIN })).toBe('https://staging.choir.news');
    expect(resolveOrigin({ envBase: 'javascript:alert(1)', locationOrigin: 'http://localhost:4173', fallback: ORIGIN })).toBe('http://localhost:4173');
    expect(resolveOrigin({ envBase: 'https://u:p@host', locationOrigin: 'https://choir.news', fallback: ORIGIN })).toBe('https://choir.news');
  });
  test('O2 a valid page origin is used for choir.news, staging previews and localhost', () => {
    expect(resolveOrigin({ envBase: '', locationOrigin: 'https://choir.news', fallback: 'https://fallback.test' })).toBe('https://choir.news');
    expect(resolveOrigin({ envBase: '', locationOrigin: 'https://staging.choir.news', fallback: 'https://fallback.test' })).toBe('https://staging.choir.news');
    expect(resolveOrigin({ envBase: '', locationOrigin: 'http://localhost:4173', fallback: 'https://fallback.test' })).toBe('http://localhost:4173');
  });
  test('O2 invalid page origins fall back to ORIGIN (choir.news), and a bad fallback still means choir.news', () => {
    for (const bad of ['null', 'file:///', 'capacitor://localhost', 'exact://app', 'javascript:alert(1)', undefined, ''])
      expect(resolveOrigin({ envBase: '', locationOrigin: bad, fallback: ORIGIN })).toBe(ORIGIN);
    expect(resolveOrigin({ envBase: '', locationOrigin: 'null', fallback: 'not-an-origin' })).toBe(DEFAULT_ORIGIN);
    expect(DEFAULT_ORIGIN).toBe('https://choir.news');
  });
});

describe('apiOrigin wiring', () => {
  test('O3 web uses the page origin for url() and authedURL(); no location keeps ORIGIN', () => {
    const envSet = !!process.env.API_BASE_URL;                         // an externally baked setting would win by design
    if (!envSet) {
      withLocation('http://localhost:4173', () => {
        expect(configuredOrigin('https://fallback.test')).toBe('http://localhost:4173');
        expect(apiOrigin()).toBe('http://localhost:4173');
        expect(url('/api/paper/front', { limit: 10 })).toBe('http://localhost:4173/api/paper/front?limit=10');
        expect(authedURL('/api/files/ab', { z: 1, a: 'x/y' })).toBe('http://localhost:4173/api/files/ab?a=x/y&z=1');
      });
      withLocation('https://choir.news', () => {
        expect(apiOrigin()).toBe('https://choir.news');
        expect(url('/api/x')).toBe('https://choir.news/api/x');
      });
      withLocation('capacitor://localhost', () => {
        expect(apiOrigin()).toBe(ORIGIN);
        expect(url('/api/x')).toBe(`${ORIGIN}/api/x`);
      });
      withLocation(undefined, () => {
        expect(apiOrigin()).toBe(ORIGIN);
        expect(url('/api/x')).toBe(`${ORIGIN}/api/x`);
        expect(authedURL('/api/x')).toBe(`${ORIGIN}/api/x`);
      });
    }
  });
  test('O3b Exact Web hides location, so the page origin comes from the choirWeb bridge', () => {
    const envSet = !!process.env.API_BASE_URL;
    if (envSet) return;
    const g = globalThis as { choirWeb?: unknown };
    const before = g.choirWeb;
    try {
      withLocation(undefined, () => {
        g.choirWeb = { href: () => 'https://preview.example/exact/?page=paper' };
        expect(configuredOrigin('https://fallback.test')).toBe('https://preview.example');
        expect(apiOrigin()).toBe('https://preview.example');
        expect(url('/api/platform/publications/front', { limit: 100 })).toBe('https://preview.example/api/platform/publications/front?limit=100');
        g.choirWeb = { href: () => 'not a url' };
        expect(apiOrigin()).toBe(ORIGIN);
        delete g.choirWeb;
        expect(apiOrigin()).toBe(ORIGIN);
      });
    } finally {
      if (before === undefined) delete g.choirWeb; else g.choirWeb = before;
    }
  });
  test('O4 ORIGIN stays the literal grant and the passkey relying party stays choir.news', () => {
    const app = readFileSync(new URL('./app.ts', import.meta.url), 'utf8');
    expect(app).toContain("export const ORIGIN = 'https://choir.news';");
    expect(app).toContain('net.fetch ${ORIGIN}');
    expect(app).toContain('auth.passkey choir.news');
    expect(app).toContain('ceremony: { origin: ORIGIN');
    expect(ORIGIN).toBe('https://choir.news');
  });
});
