// NATIVE CODE — platform-only reason beside this file (AGENTS.md): the continuous 120 Hz off-main-thread
// CAMetalLayer GPU renderer + CADisplayLink + atomic simplex.bin persistence that shared Exact code cannot
// drive. This file embeds the complete Metal Shading Language source so Exact 2 / Exact 3 need no .metal build
// phase: it is compiled once off the main thread via MTLDevice.makeLibrary(source:options:).
// Four passes, all premultiplied source-over:
//   1. Cinnabar wash + breathing Rothko Chardonnay perimeter glow (dissolves to (0,0,0,0) at dockT = 1)
//   2. Darker-edge / luminous-core painted Verdigris arm ribbons (Section 15)
//   3. Bound peristaltic core wave-packets (luminous sea-mint/cyan inside the dark vessel)
//   4. Unbound Chardonnay mediating-field crescents + three-antinode entanglement bridges (Section 16)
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
    float4 extra;    // x=alpha, y=detail, z=isChord, w=reserved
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
    float2 c = size * float2(0.52, 0.54);
    float r = max(size.x, size.y) * 0.72;
    float u01 = saturate((length(p - c) / max(r, 1.0) - 0.08) / 0.92);
    float3 rgb = mix(CINNABAR_CENTER, CINNABAR_MID, saturate(u01 / 0.68));
    rgb = mix(rgb, CINNABAR_EDGE, saturate((u01 - 0.68) / 0.32));
    // Clouded crimson brush mists.
    float shortSide = max(1.0, min(size.x, size.y));
    float m1 = saturate(1.0 - length(p - size * float2(0.08, 0.10)) / (0.54 * shortSide));
    float m2 = saturate(1.0 - length(p - size * float2(0.92, 0.16)) / (0.44 * shortSide));
    rgb = mix(rgb, CINNABAR_DEEP, 0.35 * m1);
    rgb = mix(rgb, CINNABAR_EDGE, 0.18 * m2);
    // Breathing Rothko Chardonnay perimeter glow (the live counterpart to the painted app-icon border).
    float2 centered = p / size - float2(0.5);
    float2 q = abs(centered) * 2.0;
    float edgeDist = 1.0 - max(q.x, q.y);
    float breathing = 0.5 + 0.5 * sin(time * 0.85);
    float perimeter = exp(-max(edgeDist, 0.0) * 4.6);
    float corners = exp(-length(centered) * 3.0) * 0.10;
    float glowAmount = saturate(perimeter * (0.40 + 0.26 * breathing) + corners);
    float3 glowColor = mix(CHARDONNAY_DEEP, CHARDONNAY_LIGHT, saturate(0.35 + 0.65 * breathing));
    rgb = mix(rgb, glowColor, glowAmount * 0.78);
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
// Pass 2 — Darker-edge / luminous-core painted Verdigris arm ribbons
// ============================================================
struct StrokeOut {
    float4 position [[position]];
    float2 uv; // x = arc u, y = transverse coordinate in radius units
    float4 params;
    float4 samplesA;
    float4 samplesB;
    float4 extra;
};

vertex StrokeOut simplexStrokeVertex(uint vid [[vertex_id]],
                                     uint iid [[instance_id]],
                                     constant SimplexUniforms& u [[buffer(0)]],
                                     const device SimplexStrokeInstance* strokes [[buffer(1)]]) {
    const uint segments = 28;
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

    SimplexStrokeInstance inst = strokes[iid];
    float inv = 1.0 - s;
    float2 pos = inv * inv * inv * inst.p0 + 3.0 * inv * inv * s * inst.p1 + 3.0 * inv * s * s * inst.p2 + s * s * s * inst.p3;
    float2 d = 3.0 * inv * inv * (inst.p1 - inst.p0) + 6.0 * inv * s * (inst.p2 - inst.p1) + 3.0 * s * s * (inst.p3 - inst.p2);
    float dl = length(d);
    float2 tangent = dl > 1e-5 ? d / dl : float2(1.0, 0.0);
    float2 normal = float2(-tangent.y, tangent.x);
    float halfWidth = max(0.5, inst.params.x);
    float extent = halfWidth * 1.65;
    float2 world = pos + normal * (side * extent);
    float2 size = max(u.sizeAndScale.xy, float2(1.0));
    float2 ndc = float2(world.x / size.x * 2.0 - 1.0, 1.0 - world.y / size.y * 2.0);
    StrokeOut o;
    o.position = float4(ndc, 0.0, 1.0);
    o.uv = float2(s, side * 1.65);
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

    float anatomy = 0.78 + 0.24 * sin(PI * uArc) - 0.14 * uArc * uArc * uArc * uArc;
    float sway = (0.014 + 0.022 * min(1.0, meta)) * (0.50 * sin(PI * uArc) + 0.42 * sin(3.0 * PI * uArc - phase * 2.4));
    float brush = sin(uArc * 37.0 + seed * 19.0) * 0.6 + sin(uArc * 71.0 + seed * 7.0) * 0.4;
    float textureVariation = 1.0 + 0.035 * detail * brush;
    float radiusMod = max(0.001, anatomy * (1.0 + 0.24 * min(1.3, meta)) * textureVariation);
    float r = abs(cross - sway) / radiusMod;
    float aa = max(fwidth(r), 0.001);

    // Section 15: luminous core r in [0, 0.55], darker pine/Prussian rim, soft feather to alpha 0 at r = 1.
    float eNorm = saturate(energy / 3.0);
    float3 core;
    if (eNorm <= 0.55) {
        core = mix(VERDIGRIS_BODY, VERDIGRIS_HALO, eNorm / 0.55);
    } else {
        core = mix(VERDIGRIS_HALO, VERDIGRIS_MINT, (eNorm - 0.55) / 0.45);
    }
    float warm = 0.030 * sin(2.0 * PI * uArc + 0.4) * eNorm;
    core.r = clamp(core.r + warm, 0.0, 1.0);
    core.b = clamp(core.b - warm * 0.6, 0.0, 1.0);
    float3 rim = mix(PINE_ABYSS, PINE_DEEPER, eNorm);
    rim = mix(rim, PRUSSIAN_SHADOW, 0.62 * eNorm);
    float pigment = 0.010 * sin(2.0 * PI * uArc * 1.5 + 1.1) * (0.4 + 0.6 * eNorm);
    rim += float3(pigment * 0.35, pigment * 0.65, pigment);

    float3 col;
    float alpha;
    if (r <= 0.55) {
        col = core;
        alpha = 1.0;
    } else if (r < 0.88) {
        float t = smoothstep(0.55, 0.68, r);
        col = mix(core, rim, t);
        alpha = 1.0;
    } else {
        float t = saturate((r - 0.88) / 0.12);
        col = mix(rim, CINNABAR_DEEP, 0.55 * t);
        alpha = 1.0 - smoothstep(0.0, 1.0, t);
    }
    // Derivative-based antialiasing at the outer feather and soft rounded brush ends.
    alpha *= 1.0 - smoothstep(0.94 - aa, 1.02 + aa, r);
    alpha *= smoothstep(0.0, 0.025, uArc) * (1.0 - smoothstep(0.975, 1.0, uArc));
    alpha *= alphaMod;
    if (alpha <= 0.001) return float4(0.0);
    float3 rgb = clamp(col, 0.0, 1.0);
    return float4(rgb * alpha, alpha);
}

// ============================================================
// Pass 3 — Bound core illumination wave-packets (luminous sea-mint/cyan)
// Pass 4 (kind 1) — Unbound energy in warm luminous Chardonnay (crescent + wake)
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
    if (kind > 0.5) {
        // Unbound energy / entanglement bridge: warm Chardonnay three nested open arcs (never a luminous ball).
        float3 accum = float3(0.0);
        float cover = 0.0;
        float boost = min(1.0, energy * 0.4);
        for (int k = 0; k < 3; k++) {
            float drift = fract(in.params.z * 0.1591549 + time * 0.55 + float(k) / 3.0 + in.extra.y * 0.1);
            float r = 0.45 + drift * (1.7 + 0.6 * boost);
            float spread = 0.72 + 0.44 * drift;
            float2 local = p * 1.85 + float2(0.35 * r, 0.0);
            float angle = clamp(atan2(local.y, local.x), -spread, spread);
            float2 nearest = r * float2(cos(angle), sin(angle));
            float dist = length(local - nearest);
            float halfWidth = max(0.12, 0.5 * (0.14 - 0.08 * drift));
            float coverage = 1.0 - smoothstep(halfWidth - 0.10, halfWidth + 0.10, dist);
            float ca = coverage * sin(PI * drift) * (0.60 - 0.12 * float(k));
            float3 cc = mix(CHARDONNAY_LIGHT, CHARDONNAY_CORE, saturate(1.0 - dist * 2.5));
            accum += cc * ca;
            cover += ca;
        }
        float a = saturate(cover) * alpha * saturate(0.35 + energy * 0.5);
        if (a <= 0.001) return float4(0.0);
        float3 col = accum / max(cover, 0.0001);
        col = mix(col, CHARDONNAY_DEEP, 0.16);
        return float4(clamp(col, 0.0, 1.0) * a, a);
    } else {
        // Bound core packet: luminous sea-mint/cyan inside the dark-rimmed Verdigris vessel.
        float d = length(p);
        float core = exp(-d * d * 5.5);
        float halo = exp(-d * d * 1.8) * 0.34;
        float crescent = (1.0 - smoothstep(0.0, 0.16, abs(d - 0.58))) * 0.30;
        float a = saturate(core + halo + crescent) * alpha * saturate(0.55 + energy * 0.4);
        if (a <= 0.001) return float4(0.0);
        float3 col = mix(VERDIGRIS_HALO, VERDIGRIS_MINT, saturate(core));
        col = mix(col, ENTANGLEMENT, saturate(core * core));
        return float4(clamp(col, 0.0, 1.0) * a, a);
    }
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
    const uint segments = 24;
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
    float standing = sin(3.0 * PI * s) * cos(time * 5.4 + b.params.z);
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
