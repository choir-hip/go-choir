// NATIVE CODE — platform-only reason beside this file (AGENTS.md): the continuous 120 Hz off-main-thread
// CAMetalLayer GPU renderer + CADisplayLink + atomic simplex.bin persistence that shared Exact code cannot
// drive. This file embeds the complete Metal Shading Language source so Exact 2 / Exact 3 need no .metal build
// phase: it is compiled once off the main thread via MTLDevice.makeLibrary(source:options:).
// Passes, all premultiplied source-over:
//   1. Cinnabar wash + breathing Rothko Chardonnay perimeter glow (dissolves to (0,0,0,0) at dockT = 1)
//   2. Painterly Verdigris arms (Section 15): true rounded brush tips (2D capsule distance, never square cuts),
//      a luminous core that darkens smoothly into Pine-Teal and feathers broadly into the field (no opaque
//      black outline); bound peristaltic energy brightens the core INSIDE the stroke, never as spherical orbs
//   3. (retired in Build 14: bound spherical packets; the pipeline is kept for the free quanta only)
//   4. Unbound Chardonnay mediating-field open wave-front crescents + standing-wave entanglement bridges
//      (Section 16). Every time-varying term is gated on (1 - reduceMotion).
import Foundation

public enum SimplexMetalShaders {
    public static let washVertex = "simplexWashVertex"
    public static let washFragment = "simplexWashFragment"
    public static let strokeVertex = "simplexStrokeVertex"
    public static let strokeFragment = "simplexStrokeFragment"
    public static let quantumVertex = "simplexQuantumVertex"
    public static let quantumFragment = "simplexQuantumFragment"
    public static let bridgeVertex = "simplexBridgeVertex"
    public static let bridgeFragment = "simplexBridgeFragment"
    /// Stations along a stroke: two round cap stations (start and end) plus the arc interior; the host draws
    /// `strokeSegments * 6` vertices per instance.
    public static let strokeSegments = 30
    public static let bridgeSegments = 24

    public static let source: String = #"""
#include <metal_stdlib>
using namespace metal;

constant float PI = 3.14159265358979323846;

struct SimplexUniforms {
    float4 sizeAndScale; // x=w, y=h in points, z=scale, w=time
    float4 camera;       // x=cx, y=cy, z=radius, w=dockT
    float4 wash;         // x=washAlpha, y=detail, z=reduceMotion, w=dockT
    float4 anchor;       // x,y,w,h in points
};

struct SimplexStrokeInstance {
    float2 p0;
    float2 p1;
    float2 p2;
    float2 p3;
    float4 params;   // x=halfWidth, y=energyScale, z=strokePhase, w=seed
    float4 samplesA; // energies 0..3
    float4 samplesB; // energies 4..7
    float4 extra;    // x=alpha, y=detail, z=isChord, w=string amplitude in points (> 0 marks the 1-simplex line)
};

struct SimplexQuantumInstance {
    float2 position;
    float2 tangent;
    float4 params; // x=size, y=energy, z=phase, w=kind (1 free)
    float4 extra;  // x=alpha, y=seed, z=edge, w=detail
};

struct SimplexBridgeInstance {
    float2 a;
    float2 b;
    float4 params; // x=coupling, y=baseWidth, z=phase, w=seed
    float4 extra;  // x=alpha, y=kind, z=seed, w=reserved
};

// ---- palette (sRGB values matching SimplexPalette.swift) ----
constant float3 CINNABAR_CENTER = float3(0.5882, 0.0235, 0.0431); // #96060b
constant float3 CINNABAR_DEEP   = float3(0.5608, 0.1137, 0.0941); // #8F1D18
constant float3 CINNABAR_MID    = float3(0.6392, 0.1412, 0.1137); // #A3241D
constant float3 CINNABAR_EDGE   = float3(0.7216, 0.2863, 0.2980); // #B8494C
constant float3 CHARDONNAY_LIGHT= float3(0.9608, 0.8588, 0.5804); // #F5DB94
constant float3 CHARDONNAY_CORE = float3(0.9882, 0.9216, 0.7216); // #FCEBB8
constant float3 CHARDONNAY_MID  = float3(0.8784, 0.7412, 0.3882); // #E0BD63
constant float3 CHARDONNAY_DEEP = float3(0.7412, 0.5608, 0.2314); // #BD8F3B
constant float3 VERDIGRIS_REST  = float3(0.0157, 0.4314, 0.4549); // #046E74 deep resting painted Verdigris
constant float3 VERDIGRIS_REST_DEEP  = float3(0.0118, 0.3451, 0.3686); // #03585E
constant float3 VERDIGRIS_REST_LIGHT = float3(0.0314, 0.5020, 0.5176); // #088084
constant float3 VERDIGRIS_BODY  = float3(0.0471, 0.5725, 0.5647); // #0C9290
constant float3 VERDIGRIS_HALO  = float3(0.1882, 0.8392, 0.8078); // #30D6CE
constant float3 VERDIGRIS_MINT  = float3(0.6039, 0.9804, 0.9412); // #9AFAF0
constant float3 PINE_ABYSS      = float3(0.0078, 0.2039, 0.2196); // #023438
constant float3 PINE_DEEPER     = float3(0.0039, 0.1333, 0.1490); // #012226
constant float3 PRUSSIAN_SHADOW = float3(0.0118, 0.0784, 0.1490); // #031426
constant float3 ENTANGLEMENT    = float3(0.8431, 1.0000, 0.9725); // #D7FFF8

float hash21(float2 p) {
    p = fract(p * float2(123.34, 456.21));
    p += dot(p, p + 45.32);
    return fract(p.x * p.y);
}

// Deterministic value noise / fBm (no textures): hand-painted irregularity for the Verdigris strokes.
float hash11(float p) {
    p = fract(p * 0.1031);
    p *= p + 33.33;
    p *= p + p;
    return fract(p);
}

float vnoise1(float x) {
    float i = floor(x);
    float f = x - i;
    f = f * f * (3.0 - 2.0 * f);
    return mix(hash11(i), hash11(i + 1.0), f);
}

// 3 octaves, normalised to ~[0,1] centred on 0.5.
float fbm1(float x) {
    return (vnoise1(x) * 0.55 + vnoise1(x * 2.07 + 17.3) * 0.30 + vnoise1(x * 4.13 + 5.1) * 0.15);
}

float vnoise2(float2 p) {
    float2 i = floor(p);
    float2 f = p - i;
    f = f * f * (3.0 - 2.0 * f);
    float a = hash21(i);
    float b = hash21(i + float2(1.0, 0.0));
    float c = hash21(i + float2(0.0, 1.0));
    float d = hash21(i + float2(1.0, 1.0));
    return mix(mix(a, b, f.x), mix(c, d, f.x), f.y);
}

float fbm2(float2 p) {
    return (vnoise2(p) * 0.55 + vnoise2(p * 2.03 + float2(11.7, 3.9)) * 0.30 + vnoise2(p * 4.07 + float2(2.3, 8.1)) * 0.15);
}

float paperNoise(float2 p) {
    float n1 = hash21(floor(p * 0.55));
    float n2 = hash21(floor(p * 0.30) + 7.0);
    return n1 * 0.6 + n2 * 0.4;
}

// ============================================================
// Pass 1 — Cinnabar atmosphere + breathing Rothko Chardonnay perimeter glow
// ============================================================
struct WashOut {
    float4 position [[position]];
};

vertex WashOut simplexWashVertex(uint vid [[vertex_id]]) {
    float2 p = float2(float((vid << 1) & 2), float(vid & 2));
    WashOut o;
    o.position = float4(p * 2.0 - 1.0, 0.0, 1.0);
    return o;
}

fragment float4 simplexWashFragment(WashOut in [[stage_in]],
                                    constant SimplexUniforms& u [[buffer(0)]]) {
    float scale = max(1.0, u.sizeAndScale.z);
    float2 size = max(u.sizeAndScale.xy, float2(1.0));
    float time = u.sizeAndScale.w;
    float washAlpha = saturate(u.wash.x);
    if (washAlpha <= 0.0001) {
        return float4(0.0);
    }
    float2 p = in.position.xy / scale;
    float2 uv = p / size;
    float shortSide = max(1.0, min(size.x, size.y));
    float motion = 1.0 - saturate(u.wash.z); // Reduce Motion freezes every time-varying term
    float breathing = 0.5 + 0.5 * sin(time * 0.85 * motion);

    // Mark Rothko rectangular color-field composition:
    // A tall vertical rectangle of deep, luminous Cinnabar red suspended inside a warm Chardonnay ochre
    // rectangular surround. Built as a separable product of horizontal and vertical feathered brush masks
    // (insideX * insideY) so all four straight edges stay architectural and the four corners soften naturally
    // with zero 45-degree miter crease and zero oval/radial reverse vignette.
    float marginX = shortSide * 0.062;
    float marginY = shortSide * 0.068;
    float2 halfBox = max(float2(1.0), size * 0.5 - float2(marginX, marginY));

    // Anisotropic hand-brushed Rothko scumble along the vertical sides and horizontal top/bottom edges.
    float2 normP = p / shortSide;
    float scumbleX = (fbm2(float2(normP.x * 9.0, normP.y * 4.5) + float2(3.1, 1.7)) - 0.5) * shortSide * 0.026
                   + (fbm2(float2(normP.x * 20.0, normP.y * 12.0) + float2(9.4, 5.2)) - 0.5) * shortSide * 0.011;
    float scumbleY = (fbm2(float2(normP.x * 4.5, normP.y * 9.0) + float2(5.7, 2.3)) - 0.5) * shortSide * 0.026
                   + (fbm2(float2(normP.x * 12.0, normP.y * 20.0) + float2(1.9, 8.6)) - 0.5) * shortSide * 0.011;
    float feather = shortSide * 0.052;
    float dx = abs(p.x - size.x * 0.5) - halfBox.x + scumbleX;
    float dy = abs(p.y - size.y * 0.5) - halfBox.y + scumbleY;
    float insideX = 1.0 - smoothstep(-feather, feather * 0.65, dx);
    float insideY = 1.0 - smoothstep(-feather, feather * 0.65, dy);
    float insideRect = insideX * insideY;
    // 0 = pure inner Cinnabar rectangle, 1 = pure outer Rothko Chardonnay rectangular border.
    float borderMix = 1.0 - insideRect;

    // Layered horizontal Rothko Cinnabar underpainting inside the rectangle (no circular radial vignette).
    float strata = fbm2(float2(uv.x * 2.2, uv.y * 5.4) + float2(1.3, 4.7));
    float cloud = fbm2(float2(uv.x * 4.8, uv.y * 3.6) + float2(7.2, 2.1));
    float dyGlow = (uv.y - 0.42) / 0.34;
    float upperGlow = exp(-(dyGlow * dyGlow));
    float3 redField = mix(CINNABAR_DEEP, CINNABAR_CENTER, saturate(0.42 + 0.48 * strata + 0.16 * upperGlow));
    redField = mix(redField, CINNABAR_MID, saturate((cloud - 0.34) * 0.62));
    // Warm translucent edge where the red pigment thins over the Chardonnay ground along the rectangular rim.
    float rimX = 1.0 - smoothstep(-feather * 2.1, feather * 0.2, dx);
    float rimY = 1.0 - smoothstep(-feather * 2.1, feather * 0.2, dy);
    float rimThin = saturate(1.0 - rimX * rimY);
    redField = mix(redField, CINNABAR_EDGE, rimThin * 0.42);

    // Warm Rothko Chardonnay ochre rectangular surround, gently breathing with time.
    float3 borderCol = mix(CHARDONNAY_DEEP, CHARDONNAY_MID, saturate(0.42 + 0.34 * breathing + 0.18 * (strata - 0.5)));
    borderCol = mix(borderCol, CHARDONNAY_LIGHT, saturate(0.16 + 0.24 * breathing + 0.12 * (cloud - 0.5)));
    float3 rgb = mix(redField, borderCol, borderMix);

    // Soft Chardonnay halo around the docked anchor pulling inward during docking.
    float dockT = saturate(u.camera.w);
    float2 anchorCenter = u.anchor.xy + u.anchor.zw * 0.5;
    float anchorSide = max(min(u.anchor.z, u.anchor.w), 1.0);
    float inner = exp(-max(0.0, length(p - anchorCenter) - anchorSide * 0.85) / (anchorSide * 0.65));
    rgb = mix(rgb, CHARDONNAY_CORE, saturate(inner * 0.22 * (0.3 + 0.7 * dockT)));
    // Deterministic grain anchored in screen coordinates (temporally stable).
    float grain = paperNoise(p) - 0.5;
    rgb += grain * float3(0.010, 0.006, 0.005);
    float a = washAlpha;
    return float4(clamp(rgb, 0.0, 1.0) * a, a);
}

// ============================================================
// Pass 2 — Painterly Verdigris arms: luminous core, darker Pine-Teal edge, soft dry-brush feather,
// true rounded/tapered brush tips
// ============================================================
struct StrokeOut {
    float4 position [[position]];
    float2 uv;  // x = arc u (clamped to [0,1]), y = transverse coordinate in halfWidth units
    float cap;  // longitudinal overshoot past the end point in halfWidth units (signed, 0 inside the arc)
    float4 params;
    float4 samplesA;
    float4 samplesB;
    float4 extra;
};

vertex StrokeOut simplexStrokeVertex(uint vid [[vertex_id]],
                                     uint iid [[instance_id]],
                                     constant SimplexUniforms& u [[buffer(0)]],
                                     const device SimplexStrokeInstance* strokes [[buffer(1)]]) {
    const uint segments = \#(strokeSegments);
    const float pad = 2.4; // quad half-extent in halfWidth units (covers the wide dry-brush penumbra, meander and round caps)
    uint seg = vid / 6;
    uint corner = vid % 6;
    uint station = seg;
    float side = -1.0;
    if (corner == 1) { station = seg + 1; side = -1.0; }
    else if (corner == 2) { station = seg; side = 1.0; }
    else if (corner == 3) { station = seg; side = 1.0; }
    else if (corner == 4) { station = seg + 1; side = -1.0; }
    else if (corner == 5) { station = seg + 1; side = 1.0; }
    // Stations: 0 = start cap tip (past p0), 1...segments-1 = the arc, segments = end cap tip (past p3).
    float s = 0.0;
    float over = 0.0;
    if (station == 0) { s = 0.0; over = -1.0; }
    else if (station >= segments) { s = 1.0; over = 1.0; }
    else { s = float(station - 1) / float(segments - 2); }

    SimplexStrokeInstance inst = strokes[iid];
    float inv = 1.0 - s;
    float2 pos = inv * inv * inv * inst.p0 + 3.0 * inv * inv * s * inst.p1 + 3.0 * inv * s * s * inst.p2 + s * s * s * inst.p3;
    float2 d = 3.0 * inv * inv * (inst.p1 - inst.p0) + 6.0 * inv * s * (inst.p2 - inst.p1) + 3.0 * s * s * (inst.p3 - inst.p2);
    float dl = length(d);
    float2 chord = inst.p3 - inst.p0;
    float2 tangent = dl > 1e-5 ? d / dl : (length(chord) > 1e-5 ? normalize(chord) : float2(1.0, 0.0));
    float2 normal = float2(-tangent.y, tangent.x);
    // The 1-simplex (listening): speech-resonant standing-wave displacement of the line along its normal.
    // disp(s) = A sin(PI s) (h1 breath + h2 sin(2 PI s + 7 t) + h3 sin(3 PI s - 11 t)); the sin(PI s) factor pins both
    // ends so the stroke is always a full line segment. Every time term is gated on (1 - reduceMotion).
    if (inst.extra.w > 0.0) {
        float motion = 1.0 - saturate(u.wash.z);
        float t = u.sizeAndScale.w * motion;
        float drive = saturate(inst.params.y);
        float h1 = 0.75 + 0.25 * sin(2.3 * t);
        float h2 = 0.30 + 0.60 * drive;
        float h3 = 0.16 + 0.54 * drive;
        float norm = 1.0 / (1.0 + h2 + h3);
        float a1 = 7.0, a2 = 11.0;
        float sp = sin(PI * s), cp = cos(PI * s);
        float w2 = sin(2.0 * PI * s + a1 * t), w3 = sin(3.0 * PI * s - a2 * t);
        float inner = h1 + h2 * w2 + h3 * w3;
        float dInner = h2 * 2.0 * PI * cos(2.0 * PI * s + a1 * t) + h3 * 3.0 * PI * cos(3.0 * PI * s - a2 * t);
        float disp = inst.extra.w * norm * sp * inner;
        float dDisp = inst.extra.w * norm * (PI * cp * inner + sp * dInner);
        pos += normal * disp;
        // Re-derive the tangent of the displaced curve so the stroke quad follows the ripple.
        float2 t2 = d + normal * dDisp;
        float tl2 = length(t2);
        if (tl2 > 1e-5) { tangent = t2 / tl2; normal = float2(-tangent.y, tangent.x); }
    }
    float halfWidth = max(0.5, inst.params.x);
    float extent = halfWidth * pad;
    float2 world = pos + tangent * (over * extent) + normal * (side * extent);
    float2 size = max(u.sizeAndScale.xy, float2(1.0));
    float2 ndc = float2(world.x / size.x * 2.0 - 1.0, 1.0 - world.y / size.y * 2.0);
    StrokeOut o;
    o.position = float4(ndc, 0.0, 1.0);
    o.uv = float2(s, side * pad);
    o.cap = over * pad;
    o.params = inst.params;
    o.samplesA = inst.samplesA;
    o.samplesB = inst.samplesB;
    o.extra = inst.extra;
    return o;
}

float strokeSampleAt(float4 a, float4 b, int i) {
    if (i <= 0) return a.x;
    if (i == 1) return a.y;
    if (i == 2) return a.z;
    if (i == 3) return a.w;
    if (i == 4) return b.x;
    if (i == 5) return b.y;
    if (i == 6) return b.z;
    return b.w;
}

float strokeEnergy(float4 a, float4 b, float u) {
    float x = clamp(u, 0.0, 1.0) * 7.0;
    int i0 = int(floor(x));
    int i1 = min(7, i0 + 1);
    float f = x - float(i0);
    return mix(strokeSampleAt(a, b, i0), strokeSampleAt(a, b, i1), f);
}

fragment float4 simplexStrokeFragment(StrokeOut in [[stage_in]],
                                      constant SimplexUniforms& u [[buffer(0)]]) {
    float uArc = clamp(in.uv.x, 0.0, 1.0);
    float cross = in.uv.y;
    float energy = strokeEnergy(in.samplesA, in.samplesB, uArc);
    float meta = min(1.7, energy);
    float phase = in.params.z;
    float seed = in.params.w;
    float detail = in.extra.y;
    float alphaMod = in.extra.x;
    float motion = 1.0 - saturate(u.wash.z);

    // ---- Irregular hand-painted spine, pressure and edges (noise-driven; stronger at hero scale via `detail`).
    // Geometric brush orientation (never random):
    // - outer arm (params.y >= 0): uArc = 0 is the lifted open tail, uArc = 1 is the loaded outer corner;
    // - inner arm / chord (params.y < 0): uArc = 0 is the loaded outer corner, uArc = 1 is the central apex origin
    //   where the three strokes radiate out from one point and dissolve in opacity toward the center;
    // - 1-simplex speech string (extra.w > 0): softens symmetrically toward both ends.
    float isString = step(0.0001, in.extra.w);
    float isInner = (1.0 - isString) * step(in.params.y, -0.01);
    float uT = (isString > 0.5)
        ? (1.0 - abs(uArc * 2.0 - 1.0))
        : (isInner > 0.5 ? (1.0 - uArc) : uArc);        // 0 = fading center origin / open tail, 1 = loaded corner
    float meanderEnv = 0.45 + 0.55 * sin(PI * uArc);    // the hand stays near the corners it joins
    float meander = (fbm1(uArc * 3.8 + seed * 17.0) - 0.5) * (0.38 + 0.24 * detail) * meanderEnv;
    float pressure = 0.72 + 0.42 * fbm1(uArc * 5.2 + seed * 31.0);
    float taper = mix(0.62, 1.0, smoothstep(0.0, 0.56, uT)) * (1.0 - 0.14 * smoothstep(0.82, 1.0, uT));
    float swell = 0.86 + 0.14 * sin(PI * uArc);
    float sway = (0.014 + 0.022 * min(1.0, meta)) * (0.50 * sin(PI * uArc) + 0.42 * sin(3.0 * PI * uArc - phase * 2.4 * motion));
    float crossC = cross - sway - meander;
    float sideSel = clamp(crossC * 1.6, -1.0, 1.0);     // smooth left/right selector (no seam on the spine)
    float edgeJitter = (fbm2(float2(uArc * 8.5 + seed * 13.0, sideSel * 1.7 + seed * 5.0)) - 0.5) * (0.30 + 0.18 * detail);
    // The 1-simplex string breathes in width with the speech envelope (params.y) along its length.
    float timeS = u.sizeAndScale.w * motion;
    float stringDrive = saturate(in.params.y);
    float stringBreath = isString * stringDrive * (0.10 + 0.22 * (0.5 + 0.5 * sin(2.0 * PI * uArc + 5.0 * timeS + phase)));
    float radiusMod = max(0.001, pressure * taper * swell * (1.0 + 0.34 * min(1.3, meta) + stringBreath) * (1.0 + edgeJitter));
    // True 2D capsule distance to the (meandering) centerline: both ends are round, softly feathered brush tips.
    float dist = length(float2(in.cap, crossC));
    float r = dist / radiusMod;

    // ---- Directional bristle streaks (elongated ALONG the stroke) and stroke-anchored chalk stipple.
    float bristle = fbm2(float2(uArc * 5.0 + seed * 11.0, cross * 5.5 + seed * 3.0));
    float stipple = 0.62 * vnoise2(float2(uArc * 48.0, cross * 26.0) + float2(seed * 73.0, seed * 29.0))
                  + 0.38 * vnoise2(float2(uArc * 117.0, cross * 61.0) + float2(seed * 41.0, seed * 17.0));

    // Deep painted Verdigris spine at rest (#046E74; bristle streaks only between #03585E and #088084, inner chords
    // included): it NEVER glows on its own. Only where a bound quantum's pulse is right here (energy > 0) does the
    // spine ramp to luminous halo -> mint -> hot entanglement crest.
    float eNorm = saturate(energy / 1.6);
    float streakLift = (bristle - 0.5) * (0.55 + 0.35 * detail);
    float3 restCore = mix(VERDIGRIS_REST, streakLift > 0.0 ? VERDIGRIS_REST_LIGHT : VERDIGRIS_REST_DEEP,
                          saturate(abs(streakLift) * (0.9 + 0.5 * detail)));
    float3 core;
    if (eNorm <= 0.40) {
        core = mix(restCore, VERDIGRIS_HALO, eNorm / 0.40);
    } else if (eNorm <= 0.75) {
        core = mix(VERDIGRIS_HALO, VERDIGRIS_MINT, (eNorm - 0.40) / 0.35);
    } else {
        core = mix(VERDIGRIS_MINT, ENTANGLEMENT, (eNorm - 0.75) / 0.25);
    }
    float warm = 0.030 * sin(2.0 * PI * uArc + 0.4) * eNorm;
    core.r = clamp(core.r + warm, 0.0, 1.0);
    core.b = clamp(core.b - warm * 0.6, 0.0, 1.0);
    // Deep Pine-Teal outer body/edge: strictly darker than the spine (Section 15), melting without any hard rim;
    // it deepens toward Prussian shadow right around a traveling pulse.
    float3 rim = mix(mix(PINE_ABYSS, VERDIGRIS_REST_DEEP, 0.55), PRUSSIAN_SHADOW, 0.55 * eNorm);
    float pigment = 0.010 * sin(2.0 * PI * uArc * 1.5 + 1.1) * (0.4 + 0.6 * eNorm);
    rim += float3(pigment * 0.35, pigment * 0.65, pigment);
    float3 edge = mix(rim, CINNABAR_DEEP, 0.38 * smoothstep(0.62, 1.30, r)); // the smoky edge melts into the field
    float darken = smoothstep(0.30, 0.90, r + 0.06 * (bristle - 0.5)) * 0.85;
    float3 col = mix(core, edge, darken);

    // ---- Soft smoky dry-brush alpha: starts fading early and melts wide into the field (no outline, no cutoff).
    // Kept soft and organic at button scale too so docked strokes never look sharp or angular.
    float outerEdge = 1.24 + 0.18 * saturate(detail) + 0.24 * bristle * saturate(detail + 0.45);
    float alpha = 0.94 * (1.0 - smoothstep(0.24, outerEdge, r));
    // Center-origin & lifted-tail opacity dissolution: inner strokes radiate from the single central apex (reach 0.90)
    // and dissolve smoothly to 0 opacity at uT -> 0 so the negative space at the center comes from faded paint rather
    // than a blunt early cutoff; outer tails lift off softly while the shared outer corners (uT -> 1) stay dense.
    float endFadeLen = mix(0.20, 0.42, isInner);
    float endFade = smoothstep(0.0, endFadeLen, uT);
    float centerVeil = mix(endFade, pow(endFade, 1.15), isInner) * (1.0 + 0.16 * eNorm * isInner * (1.0 - endFade));
    alpha *= mix(centerVeil, smoothstep(0.0, 0.12, uT), isString);
    // Lifted tail / center mist: the dry brush skips, leaving bristle gaps that thicken toward the origin/tip.
    float tailT = 1.0 - smoothstep(0.0, 0.44, uT);
    alpha *= mix(1.0, saturate(0.42 + 0.92 * bristle), tailT * (0.34 + 0.52 * saturate(detail)));
    // Chalky airbrush stipple concentrated in the outer penumbra.
    float penumbra = smoothstep(0.55, 1.05, r) * saturate(0.20 + detail);
    alpha *= mix(1.0, saturate(0.22 + 1.45 * stipple), 0.75 * penumbra);
    alpha *= alphaMod;
    if (alpha <= 0.001) return float4(0.0);
    float3 rgb = clamp(col, 0.0, 1.0);
    return float4(rgb * alpha, alpha);
}

// ============================================================
// Pass 4 — Unbound energy in warm luminous Chardonnay: delicate open wave-front crescents (never closed
// circles and never spherical bokeh). Bound energy is expressed inside the Verdigris strokes (Pass 2).
// ============================================================
struct QuantumOut {
    float4 position [[position]];
    float2 uv;
    float4 params;
    float4 extra;
};

vertex QuantumOut simplexQuantumVertex(uint vid [[vertex_id]],
                                       uint iid [[instance_id]],
                                       constant SimplexUniforms& u [[buffer(0)]],
                                       const device SimplexQuantumInstance* quanta [[buffer(1)]]) {
    uint cornerIndex = vid % 6;
    float2 corner = float2(-1.0, -1.0);
    if (cornerIndex == 1) corner = float2(1.0, -1.0);
    else if (cornerIndex == 2) corner = float2(-1.0, 1.0);
    else if (cornerIndex == 3) corner = float2(-1.0, 1.0);
    else if (cornerIndex == 4) corner = float2(1.0, -1.0);
    else if (cornerIndex == 5) corner = float2(1.0, 1.0);
    SimplexQuantumInstance q = quanta[iid];
    float tl = length(q.tangent);
    float2 tangent = tl > 1e-5 ? q.tangent / tl : float2(1.0, 0.0);
    float2 normal = float2(-tangent.y, tangent.x);
    float extent = max(1.5, q.params.x) * 1.85;
    float2 world = q.position + (tangent * corner.x + normal * corner.y) * extent;
    float2 size = max(u.sizeAndScale.xy, float2(1.0));
    float2 ndc = float2(world.x / size.x * 2.0 - 1.0, 1.0 - world.y / size.y * 2.0);
    QuantumOut o;
    o.position = float4(ndc, 0.0, 1.0);
    o.uv = corner;
    o.params = q.params;
    o.extra = q.extra;
    return o;
}

fragment float4 simplexQuantumFragment(QuantumOut in [[stage_in]],
                                       constant SimplexUniforms& u [[buffer(0)]]) {
    float2 p = in.uv;
    float kind = in.params.w;
    float energy = max(0.0, in.params.y);
    float alpha = in.extra.x;
    float time = u.sizeAndScale.w;
    // Bound packets no longer draw (they were spherical orbs sitting on the strokes); only unbound waves do.
    if (kind <= 0.5) { return float4(0.0); }
    float motion = 1.0 - saturate(u.wash.z);
    // Unbound energy: warm Chardonnay three nested open arcs.
    float3 accum = float3(0.0);
    float cover = 0.0;
    float boost = min(1.0, energy * 0.4);
    for (int k = 0; k < 3; k++) {
        float drift = fract(in.params.z * 0.1591549 + time * 0.55 * motion + float(k) / 3.0 + in.extra.y * 0.1);
        float r = 0.45 + drift * (1.7 + 0.6 * boost);
        float spread = 0.72 + 0.44 * drift;
        float2 local = p * 1.85 + float2(0.35 * r, 0.0);
        float angle = clamp(atan2(local.y, local.x), -spread, spread);
        float2 nearest = r * float2(cos(angle), sin(angle));
        float dist = length(local - nearest);
        float halfWidth = max(0.10, 0.5 * (0.12 - 0.07 * drift));
        float coverage = 1.0 - smoothstep(halfWidth - 0.08, halfWidth + 0.08, dist);
        float ca = coverage * sin(PI * drift) * (0.55 - 0.12 * float(k));
        float3 cc = mix(CHARDONNAY_LIGHT, CHARDONNAY_CORE, saturate(1.0 - dist * 2.5));
        accum += cc * ca;
        cover += ca;
    }
    float a = saturate(cover) * alpha * saturate(0.30 + energy * 0.45);
    if (a <= 0.001) return float4(0.0);
    float3 col = accum / max(cover, 0.0001);
    col = mix(col, CHARDONNAY_DEEP, 0.16);
    return float4(clamp(col, 0.0, 1.0) * a, a);
}

// ============================================================
// Pass 4 — Three-antinode Chardonnay entanglement bridges
// ============================================================
struct BridgeOut {
    float4 position [[position]];
    float2 uv;
    float4 params;
    float4 extra;
};

vertex BridgeOut simplexBridgeVertex(uint vid [[vertex_id]],
                                     uint iid [[instance_id]],
                                     constant SimplexUniforms& u [[buffer(0)]],
                                     const device SimplexBridgeInstance* bridges [[buffer(1)]]) {
    const uint segments = \#(bridgeSegments);
    uint seg = vid / 6;
    uint corner = vid % 6;
    float s0 = float(seg) / float(segments);
    float s1 = float(seg + 1) / float(segments);
    float s = s0;
    float side = -1.0;
    if (corner == 1) { s = s1; side = -1.0; }
    else if (corner == 2) { s = s0; side = 1.0; }
    else if (corner == 3) { s = s0; side = 1.0; }
    else if (corner == 4) { s = s1; side = -1.0; }
    else if (corner == 5) { s = s1; side = 1.0; }

    SimplexBridgeInstance b = bridges[iid];
    float2 base = mix(b.a, b.b, s);
    float2 axis = b.b - b.a;
    float al = length(axis);
    float2 tangent = al > 1e-5 ? axis / al : float2(1.0, 0.0);
    float2 normal = float2(-tangent.y, tangent.x);
    float time = u.sizeAndScale.w;
    float coupling = b.params.x;
    float baseW = b.params.y;
    float motion = 1.0 - saturate(u.wash.z); // Reduce Motion freezes the standing wave
    float standing = sin(3.0 * PI * s) * cos(time * 5.4 * motion + b.params.z);
    float strandSide = fmod(abs(b.params.w), 2.0) < 1.0 ? 1.0 : -1.0;
    float displacement = strandSide * 0.80 * baseW * coupling * sin(PI * s) * standing;
    float2 world = base + normal * (displacement + side * baseW * 0.60);
    float2 size = max(u.sizeAndScale.xy, float2(1.0));
    float2 ndc = float2(world.x / size.x * 2.0 - 1.0, 1.0 - world.y / size.y * 2.0);
    BridgeOut o;
    o.position = float4(ndc, 0.0, 1.0);
    o.uv = float2(s, side);
    o.params = b.params;
    o.extra = b.extra;
    return o;
}

fragment float4 simplexBridgeFragment(BridgeOut in [[stage_in]],
                                      constant SimplexUniforms& u [[buffer(0)]]) {
    float s = clamp(in.uv.x, 0.0, 1.0);
    float side = in.uv.y;
    float alpha = in.extra.x;
    float endFade = smoothstep(0.0, 0.04, s) * (1.0 - smoothstep(0.96, 1.0, s));
    float edgeFade = 1.0 - smoothstep(0.45, 1.0, abs(side));
    float a = alpha * endFade * edgeFade;
    if (a <= 0.001) return float4(0.0);
    float core = 1.0 - smoothstep(0.0, 0.55, abs(side));
    float3 col = mix(CHARDONNAY_MID, CHARDONNAY_LIGHT, 0.5);
    col = mix(col, CHARDONNAY_CORE, core);
    col = mix(col, CHARDONNAY_DEEP, (1.0 - core) * 0.35);
    return float4(clamp(col, 0.0, 1.0) * a, a);
}
"""#
}
