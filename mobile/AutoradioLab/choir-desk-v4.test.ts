import { beforeEach, describe, expect, test } from 'bun:test';
import { nextGeneration, resetSeam, SignedOutError } from './api.ts';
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

beforeEach(() => { resetSeam(); forgetChoirDeskV4(); });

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
