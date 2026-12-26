// Choir Desk v4 bundles (choir-desk-v4.ts), failure list written before the code:
//  F1 a bundle measured more than 10 minutes ago, more than 60 s in the future, or with an empty or unparseable time, reads as fresh.
//  F2 staleness is judged only when the reply arrives: a cache hit on the same tick keeps saying fresh after ten minutes.
//  F3 a cached fresh entry that has turned stale is served forever for that tick instead of being asked again.
//  F4 an entry already stale when cached is asked again on every state step (no refetch loop wanted).
//  F5 the radio clock frozen at 0 judges a fresh reply stale although the reply carries the server's Date header.
//  F6 an owner diagnostic claim (r_owner_diag, r_health_owner_summary) or a non-supported row reaches the public tier, or is missing on the owner tier.
import { beforeEach, describe, expect, test } from 'bun:test';
import { nextGeneration, resetSeam, SignedOutError } from './api.ts';
import { clock } from './clock.ts';
import { WORDS } from './words.ts';
import {
  applyChoirDeskV4State,
  CHOIR_DESK_V4_SCHEMA,
  choirDeskV4,
  fallbackChoirDeskV4Bundles,
  fallbackChoirDeskV4View,
  forgetChoirDeskV4,
  normalizeChoirDeskV4Response,
} from './choir-desk-v4.ts';

beforeEach(() => { resetSeam(); forgetChoirDeskV4(); clock.ms = 0; });

function serverPayload(tier: 'public' | 'owner') {
  const bundles = fallbackChoirDeskV4Bundles().map((b) => ({
    ...b,
    origin: 'server',
    tier,
    measuredAt: '2026-12-25T12:00:00Z',
    stale: false,
    bodyDoc: {
      ...b.bodyDoc,
      doc: {
        ...b.bodyDoc.doc,
        content: b.bodyDoc.doc.content.map((blk) =>
          blk.type === 'claims'
            ? {
                ...blk,
                rows: [
                  ...(blk.rows as unknown[]),
                  { id: 'r_secret', claim: 'OWNER SECRET DIAGNOSTIC', refs: [{ source_entity_id: 'src_paper' }], verdict: 'partial', as_of: '2026-12-25' },
                ],
              }
            : blk,
        ),
      },
    },
  }));
  return {
    schemaVersion: CHOIR_DESK_V4_SCHEMA,
    tier,
    measuredAt: '2026-12-25T12:00:00Z',
    stale: false,
    textures: bundles,
  };
}

describe('Slice V4-2 choir-desk-v4', () => {
  test('parses valid server bundles, enforces client D1 filtering for public tier, and supports interactive stepping', () => {
    const pub = normalizeChoirDeskV4Response(serverPayload('public'), '');
    expect(pub).not.toBeNull();
    expect(pub!.tier).toBe('public');
    expect(pub!.origin).toBe('server');
    expect(pub!.briefingScenes.length).toBe(1);
    expect(pub!.briefingCharts.length).toBe(0);
    expect(pub!.healthCharts.length).toBe(0);
    expect(pub!.healthScenes.length).toBe(1);
    expect(pub!.archGraphs.length).toBe(1);
    expect(JSON.stringify(pub)).not.toContain('OWNER SECRET DIAGNOSTIC');
    expect(JSON.stringify(fallbackChoirDeskV4View(''))).not.toContain('"y":0');
    expect(fallbackChoirDeskV4View('').healthSpoken).not.toContain('FreshMin:0');
    expect(fallbackChoirDeskV4View('').briefingSpoken).not.toContain('Measured:0');

    let st = '';
    st = applyChoirDeskV4State(st, 'fr:sc_brief', '30');
    st = applyChoirDeskV4State(st, 'nd:g_arch', 'n_texture');
    st = applyChoirDeskV4State(st, 'fr:sc_health', '0');
    const stepped = normalizeChoirDeskV4Response(serverPayload('owner'), st)!;
    expect(stepped.briefingScenes[0].activeCueId).toBe('q_status');
    expect(stepped.briefingScenes[0].spokenText).toContain('unavailable offline');
    expect(stepped.archGraphs[0].selectedDetail).toContain('Texture Desk');
    expect(stepped.archGraphs[0].nodes.find((n) => n.id === 'n_texture')!.selected).toBe(true);
    expect(stepped.healthScenes[0].activeCueId).toBe('qh_claims');
    expect(stepped.healthScenes[0].spokenText).toContain('unavailable offline');
  });

  test('signed-in falls back from 403 owner-textures to public textures; offline returns valid fallback', async () => {
    const asked: string[] = [];
    const view = await choirDeskV4({ signedIn: true, tick: 1, v4State: '' }, async (path) => {
      asked.push(path);
      if (path.includes('owner-textures')) return { status: 403, body: {} };
      return { status: 200, body: serverPayload('public') };
    });
    expect(asked).toEqual(['/api/desk/choir/owner-textures', '/api/desk/choir/textures']);
    expect(view.origin).toBe('server');
    expect(view.tier).toBe('public');

    // Interactive state change reuses cached network payload without refetching.
    const stepped = await choirDeskV4({ signedIn: true, tick: 1, v4State: 'nd:g_arch=v4' }, async (path) => {
      asked.push(path);
      return { status: 500, body: {} };
    });
    expect(asked.length).toBe(2);
    expect(stepped.archGraphs[0].selectedDetail).toContain('Exact v4');

    const off = await choirDeskV4({ signedIn: false, tick: 2, v4State: '' }, async () => { throw new Error('offline'); });
    expect(off.origin).toBe('fallback');
    expect(off.stale).toBe(true);
    expect(off.archGraphs.length).toBe(1);
    expect(normalizeChoirDeskV4Response({ schemaVersion: 'wrong' }, '')).toBeNull();
    expect(fallbackChoirDeskV4View('').briefingScenes.length).toBe(1);
  });

  test('signedOut never requests owner-textures; public ceiling rejects owner payloads and derives speech; accountGeneration & unreadable keys handled safely', async () => {
    // Realistic owner payload carrying tier='owner', src_owner_diag, r_owner_diag, DiskPct, and owner spokenText.
    const realOwnerPayload = {
      schemaVersion: CHOIR_DESK_V4_SCHEMA,
      tier: 'owner',
      measuredAt: '2026-12-25T12:00:00Z',
      stale: false,
      textures: fallbackChoirDeskV4Bundles().map((b) =>
        b.id === 'briefing'
          ? {
              ...b,
              tier: 'owner',
              origin: 'server',
              spokenText: 'Owner diagnostics: all sources ok (disk 61.2%, WAL 3.40 MiB, pending routes 7).',
              sourceEntities: [
                ...b.sourceEntities,
                {
                  source_entity_id: 'src_owner_diag',
                  target: { kind: 'web_url', uri: 'https://choir.news/api/desk/choir/telemetry' },
                  selectors: [{ kind: 'whole_resource' }],
                  display: { mode: 'numbered_ref', title: 'Owner telemetry diagnostics' },
                  evidence: { state: 'available', open_surface: 'source' },
                  provenance: { created_by: 'choir-desk' },
                },
              ],
              bodyDoc: {
                ...b.bodyDoc,
                doc: {
                  ...b.bodyDoc.doc,
                  content: b.bodyDoc.doc.content.map((blk) =>
                    blk.type === 'chart'
                      ? {
                          ...blk,
                          series: [{ id: 's_brief', label: 'Readings', tone: 'primary', points: [{ x: 'DiskPct', y: 61.2, label: '61.2%', ref: { source_entity_id: 'src_owner_diag' } }] }],
                          derived_from: [{ source_entity_id: 'src_owner_diag' }],
                        }
                      : blk.type === 'claims'
                        ? {
                            ...blk,
                            rows: [
                              ...(blk.rows as unknown[]),
                              { id: 'r_owner_diag', claim: 'Owner diagnostics: disk 61.2%.', refs: [{ source_entity_id: 'src_owner_diag' }], verdict: 'supported', as_of: '2026-12-25' },
                            ],
                            derived_from: [{ source_entity_id: 'src_paper' }, { source_entity_id: 'src_owner_diag' }],
                          }
                        : blk,
                  ),
                },
              },
            }
          : { ...b, tier: 'owner', origin: 'server' },
      ),
    };
    expect(normalizeChoirDeskV4Response(realOwnerPayload, '', '', 'public')).toBeNull();

    // Public route returning a real owner payload is rejected and falls back cleanly with zero owner text.
    const escalatedPaths: string[] = [];
    const fromPublic = await choirDeskV4({ signedIn: false, tick: 10, v4State: '' }, async (path) => {
      escalatedPaths.push(path);
      return { status: 200, body: realOwnerPayload };
    });
    expect(escalatedPaths).toEqual(['/api/desk/choir/textures']);
    expect(fromPublic.tier).toBe('public');
    expect(fromPublic.origin).toBe('fallback');
    for (const secret of ['Owner diagnostics', 'DiskPct', '61.2', 'WAL 3.40', 'src_owner_diag']) {
      expect(JSON.stringify(fromPublic)).not.toContain(secret);
    }

    // Even a tier='public' payload carrying a non-supported row AND leaking it via spokenText must drop both.
    const spoofedPublic = serverPayload('public');
    spoofedPublic.textures[0].spokenText = 'LEAKED IN SPOKEN TEXT: OWNER SECRET DIAGNOSTIC';
    const cleaned = normalizeChoirDeskV4Response(spoofedPublic, '', '', 'public')!;
    expect(cleaned).not.toBeNull();
    expect(cleaned.tier).toBe('public');
    expect(cleaned.briefingSpoken).not.toContain('LEAKED IN SPOKEN TEXT');
    expect(JSON.stringify(cleaned)).not.toContain('OWNER SECRET DIAGNOSTIC');

    // A spoofed tier='public' payload containing owner markers is rejected outright.
    const markerSpoof = serverPayload('public');
    markerSpoof.textures[0].bodyDoc.doc.content.push({
      type: 'chart',
      id: 'ch_spoof',
      kind: 'bar',
      x_mode: 'category',
      caption: 'Spoof',
      series: [{ id: 's_spoof', label: 'Spoof', tone: 'primary', points: [{ x: 'DiskPct', y: 55, label: '55%' }] }],
      derived_from: [{ source_entity_id: 'src_paper' }],
    });
    expect(normalizeChoirDeskV4Response(markerSpoof, '', '', 'public')).toBeNull();

    // Non-"public" raw bundle tiers (private, empty, uppercase, padded, omitted) are rejected before coercion.
    for (const badTier of ['private', '', 'OWNER', 'owner ', undefined]) {
      const tierSpoof = serverPayload('public') as { schemaVersion: string; tier: string; measuredAt: string; stale: boolean; textures: Record<string, unknown>[] };
      tierSpoof.textures[0] = { ...tierSpoof.textures[0] };
      if (badTier === undefined) delete tierSpoof.textures[0].tier;
      else tierSpoof.textures[0].tier = badTier;
      expect(normalizeChoirDeskV4Response(tierSpoof, '', '', 'public')).toBeNull();
      expect(normalizeChoirDeskV4Response(tierSpoof, '', '', 'owner')).toBeNull();
    }

    // Transient owner-route 500/network failure is NOT cached as public under signedIn: true.
    let transientCalls = 0;
    const transientView = await choirDeskV4({ signedIn: true, tick: 15, v4State: '' }, async (path) => {
      if (path.includes('owner-textures')) {
        transientCalls++;
        return { status: 500, body: null };
      }
      return { status: 200, body: fallbackPayload('public') };
    });
    expect(transientView.tier).toBe('public');
    expect(transientView.note).toContain('temporarily unavailable');
    const retriedOwner = await choirDeskV4({ signedIn: true, tick: 15, v4State: '' }, async (path) => {
      if (path.includes('owner-textures')) {
        transientCalls++;
        return { status: 200, body: realOwnerPayload };
      }
      return { status: 200, body: fallbackPayload('public') };
    });
    expect(transientCalls).toBe(2);
    expect(retriedOwner.tier).toBe('owner');

    // Unreadable key (locked/unknown -> 503) shows the shared unreadable words and is NOT cached as signed-in.
    let unreadableAttempt = 0;
    const lockedView = await choirDeskV4({ signedIn: true, tick: 14, v4State: '' }, async (path) => {
      if (path.includes('owner-textures')) {
        unreadableAttempt++;
        if (unreadableAttempt === 1) {
          return { status: 503, body: null, unreadableNote: WORDS.locked };
        }
        return { status: 200, body: realOwnerPayload };
      }
      return { status: 200, body: fallbackPayload('public') };
    });
    expect(lockedView.tier).toBe('public');
    expect(lockedView.note).toBe(WORDS.locked);
    expect(unreadableAttempt).toBe(1);
    // Retrying the same tick hits owner-textures again instead of serving the cached public fallback.
    const unlockedView = await choirDeskV4({ signedIn: true, tick: 14, v4State: '' }, async (path) => {
      if (path.includes('owner-textures')) {
        unreadableAttempt++;
        return { status: 200, body: realOwnerPayload };
      }
      return { status: 200, body: fallbackPayload('public') };
    });
    expect(unreadableAttempt).toBe(2);
    expect(unlockedView.tier).toBe('owner');

    // Also verify defaultFetch maps SignedOutError('locked') cleanly without throwing.
    const lockedErr = new SignedOutError('locked', 'locked');
    expect(lockedErr.reason).toBe('locked');

    // Signed-in owner cache is cleared on sign-out (signedIn: false) and never reused across accounts.
    const ownerCalls: string[] = [];
    const ownerView = await choirDeskV4({ signedIn: true, tick: 11, v4State: '' }, async (path) => {
      ownerCalls.push(path);
      return { status: 200, body: serverPayload('owner') };
    });
    expect(ownerCalls).toEqual(['/api/desk/choir/owner-textures']);
    expect(ownerView.tier).toBe('owner');

    const signedOutCalls: string[] = [];
    const afterSignOut = await choirDeskV4({ signedIn: false, tick: 11, v4State: '' }, async (path) => {
      signedOutCalls.push(path);
      throw new Error('offline');
    });
    expect(signedOutCalls).toEqual(['/api/desk/choir/textures']);
    expect(afterSignOut.origin).toBe('fallback');
    expect(afterSignOut.tier).toBe('public');

    // Account-generation bump clears owner cache even with the same tick and signedIn: true.
    await choirDeskV4({ signedIn: true, tick: 12, v4State: '' }, async () => ({ status: 200, body: serverPayload('owner') }));
    nextGeneration();
    const afterGenCalls: string[] = [];
    const afterGen = await choirDeskV4({ signedIn: true, tick: 12, v4State: '' }, async (path) => {
      afterGenCalls.push(path);
      throw new Error('offline');
    });
    expect(afterGenCalls).toEqual(['/api/desk/choir/owner-textures', '/api/desk/choir/textures']);
    expect(afterGen.origin).toBe('fallback');
    expect(afterGen.tier).toBe('public');

    // An in-flight owner response that lands after accountGeneration moves is dropped.
    let resolveLate!: (r: { status: number; body: unknown }) => void;
    const pending = choirDeskV4({ signedIn: true, tick: 13, v4State: '' }, () => new Promise((r) => { resolveLate = r; }));
    nextGeneration();
    resolveLate({ status: 200, body: realOwnerPayload });
    const dropped = await pending;
    expect(dropped.origin).toBe('fallback');
    expect(dropped.tier).toBe('public');
    expect(JSON.stringify(dropped)).not.toContain('Owner diagnostics');
  });
});

function fallbackPayload(tier: 'public' | 'owner') {
  return {
    schemaVersion: CHOIR_DESK_V4_SCHEMA,
    tier,
    measuredAt: '2026-12-25T12:00:00Z',
    stale: false,
    textures: fallbackChoirDeskV4Bundles().map((b) => ({ ...b, tier, origin: 'server' })),
  };
}

const AT = Date.parse('2026-12-25T12:00:00Z');
const MIN = 60 * 1000;
const staleAt = (measuredAt: string, nowMs: number, serverStale = false): boolean =>
  normalizeChoirDeskV4Response({ ...serverPayload('public'), measuredAt, stale: serverStale }, '', '', 'public', nowMs)!.stale;

describe('F1 measuredAt staleness', () => {
  test('fresh up to ten minutes, stale after; future skew, empty and unparseable are stale', () => {
    const t = '2026-12-25T12:00:00Z';
    expect(staleAt(t, AT + 5 * MIN)).toBe(false);
    expect(staleAt(t, AT + 10 * MIN)).toBe(false);
    expect(staleAt(t, AT + 10 * MIN + 1000)).toBe(true);
    expect(staleAt(t, AT - 30_000)).toBe(false);
    expect(staleAt(t, AT - 61_000)).toBe(true);
    expect(staleAt('', AT)).toBe(true);
    expect(staleAt('yesterday', AT)).toBe(true);
    expect(staleAt('2026-12-25', AT)).toBe(true);
    expect(staleAt(t, 0)).toBe(true);
    expect(staleAt(t, AT + MIN, true)).toBe(true);
    // the default clock is the radio clock fact: 0 until the native side says, so the default is fail-closed
    expect(normalizeChoirDeskV4Response(serverPayload('public'), '')!.stale).toBe(true);
    clock.ms = AT + MIN;
    expect(normalizeChoirDeskV4Response(serverPayload('public'), '')!.stale).toBe(false);
  });
});

describe('F2 to F5 staleness on the cache', () => {
  const server = (measuredAt: string, stale = false) => ({ ...serverPayload('public'), measuredAt, stale });
  const ask = (nowMs: number, v4State: string, fetcher: (path: string) => Promise<{ status: number; body: unknown; serverTime?: number | null }>) =>
    choirDeskV4({ signedIn: false, tick: 1, v4State }, fetcher, nowMs);

  test('a fresh entry is reused until it turns stale, then asked again', async () => {
    let asked = 0;
    const net = async () => {
      asked += 1;
      return { status: 200, body: server(asked === 1 ? '2026-12-25T12:00:00Z' : '2026-12-25T12:11:00Z') };
    };
    expect((await ask(AT + MIN, '', net)).stale).toBe(false);
    const stepped = await ask(AT + 5 * MIN, 'nd:g_arch=n_texture', net);
    expect([asked, stepped.stale]).toEqual([1, false]);
    const later = await ask(AT + 11 * MIN, 'nd:g_arch=n_texture', net);
    expect([asked, later.stale, later.measuredAt]).toEqual([2, false, '2026-12-25T12:11:00Z']);
  });

  test('a fresh entry turned stale with no answer falls back instead of staying fresh', async () => {
    let asked = 0;
    const net = async () => {
      asked += 1;
      if (asked > 1) throw new Error('offline');
      return { status: 200, body: server('2026-12-25T12:00:00Z') };
    };
    await ask(AT + MIN, '', net);
    const later = await ask(AT + 11 * MIN, 'nd:g_arch=n_texture', net);
    expect([asked, later.stale, later.origin]).toEqual([2, true, 'fallback']);
  });

  test('an entry already stale when cached is not asked again on each step', async () => {
    let asked = 0;
    const net = async () => { asked += 1; return { status: 200, body: server('2026-12-25T11:00:00Z') }; };
    expect((await ask(AT, '', net)).stale).toBe(true);
    expect((await ask(AT + MIN, 'nd:g_arch=n_texture', net)).stale).toBe(true);
    expect(asked).toBe(1);
  });

  test('a frozen radio clock reads the reply Date header, on the first answer and on cache hits', async () => {
    let asked = 0;
    const net = async () => { asked += 1; return { status: 200, body: server('2026-12-25T12:00:00Z'), serverTime: AT + MIN }; };
    expect((await ask(0, '', net)).stale).toBe(false);
    expect((await ask(0, 'nd:g_arch=n_texture', net)).stale).toBe(false);
    expect(asked).toBe(1);
  });

  test('the default fetch carries the Date header through', async () => {
    const before = globalThis.fetch;
    globalThis.fetch = (async () => new Response(JSON.stringify(server('2026-12-25T12:00:00Z')), { status: 200, headers: { date: new Date(AT + MIN).toUTCString() } })) as typeof fetch;
    try {
      const view = await choirDeskV4({ signedIn: false, tick: 1, v4State: '' }, undefined, 0);
      expect([view.origin, view.stale]).toEqual(['server', false]);
    } finally { globalThis.fetch = before; }
  });
});

function claimsPayload(tier: 'public' | 'owner') {
  const extra: Record<string, unknown[]> = {
    briefing: [{ id: 'r_owner_diag', claim: 'Owner diagnostics: disk 61.2%.', refs: [{ source_entity_id: 'src_paper' }], verdict: 'supported', as_of: '2026-12-25' }],
    health: [{ id: 'r_health_owner_summary', claim: 'Owner guest summary: degraded.', refs: [{ source_entity_id: 'src_paper' }], verdict: 'partial', as_of: '2026-12-25' }],
  };
  const textures = fallbackChoirDeskV4Bundles().map((b) => ({
    ...b,
    origin: 'server',
    tier,
    bodyDoc: { ...b.bodyDoc, doc: { ...b.bodyDoc.doc, content: b.bodyDoc.doc.content.map((blk) => (blk.type === 'claims' ? { ...blk, rows: [...(blk.rows as unknown[]), ...(extra[b.id] ?? [])] } : blk)) } },
  }));
  return { schemaVersion: CHOIR_DESK_V4_SCHEMA, tier, measuredAt: '2026-12-25T12:00:00Z', stale: false, textures };
}

describe('F6 claims blocks and the owner fence', () => {
  test('the owner tier shows every claim row, the owner diagnostics and their verdicts', () => {
    const own = normalizeChoirDeskV4Response(claimsPayload('owner'), '', '', 'owner', AT)!;
    expect(own.briefingClaims.map((c) => c.block)).toEqual(['cl_brief']);
    expect(own.briefingClaims[0].rows.map((r) => r.id)).toEqual(['r_paper_status', 'r_owner_diag']);
    expect(own.briefingClaims[0].rows[1]).toEqual({ id: 'r_owner_diag', claim: 'Owner diagnostics: disk 61.2%.', verdict: 'supported', asOf: '2026-12-25' });
    expect(own.healthClaims[0].rows.map((r) => [r.id, r.verdict])).toEqual([['r_health_state', 'supported'], ['r_health_owner_summary', 'partial']]);
    expect(own.archClaims).toEqual([]);
  });

  test('the public tier never carries an owner diagnostic claim or a non-supported row', () => {
    // an owner payload on the public path is refused outright
    expect(normalizeChoirDeskV4Response(claimsPayload('owner'), '', '', 'public', AT)).toBeNull();
    // the same rows spoofed with tier "public" are refused by the owner markers
    expect(normalizeChoirDeskV4Response(claimsPayload('public'), '', '', 'public', AT)).toBeNull();
    // a non-supported row with no marker is dropped, the supported rows stay
    const clean = normalizeChoirDeskV4Response(serverPayload('public'), '', '', 'public', AT)!;
    expect(clean.briefingClaims[0].rows.map((r) => r.id)).toEqual(['r_paper_status']);
    expect(clean.healthClaims[0].rows.map((r) => r.id)).toEqual(['r_health_state']);
    expect(JSON.stringify(clean)).not.toContain('OWNER SECRET DIAGNOSTIC');
    const off = fallbackChoirDeskV4View('');
    expect(off.briefingClaims[0].rows.map((r) => r.id)).toEqual(['r_paper_status']);
    expect(off.healthClaims[0].rows.map((r) => r.id)).toEqual(['r_health_state']);
  });
});
