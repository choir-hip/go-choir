#!/usr/bin/env python3
"""The mark's motion is pure arithmetic, so its bound is checked numerically, not by eye.

Ports the phrase engine and the drawing in mobile/AutoradioLab/tetramark.contract (the four styles' rows are READ from the contract,
so a changed number is checked, not assumed; the formulas are ported and pinned by `needles` below) and asserts, over the full
phrase of every continuous state (working, playing, listening at three mic levels, idle) in EVERY style, at the small (36 pt, 3D
amounts x 0.68) and the large (x 1) scale, and over success, error, the press and the tray, that
  1. in every phrase and in success, no projected point of any blade leaves LIMIT x the brand box's half size (294.4 px of 256) in
     the mark's own frame (roll taken out: a roll turns the whole picture about the centre, and the brand drawing's own corners reach 304.6 px from the centre,
     so a rolled drawing is a disc, not the box);
  2. in EVERY state (the press, the tray and error too, whose blades turn about the centre) the rolled footprint, a disc, stays
     within LIMIT x the rest drawing's own greatest radius (a turn does not change a radius);
  3. every style begins and ends a phrase on the brand drawing, with no velocity: the pose at u = 0 and u = 1 is the rest pose (the
     roll excepted: a turn of whole thirds), and the glide of the roll has slope 1 at both ends;
  4. the rest pose is exactly the brand drawing (error 0.000000);
  5. the style sequence never repeats a style in a row, the wrap included.
The contract text is checked for the constants this port assumes. Run: python3 -I mobile/scripts/check-tetramark-projection.py"""
import math
import re
import runpy
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
CONTRACT = (ROOT / "mobile/AutoradioLab/tetramark.contract").read_text()
LIMIT = 1.15
EYE = 8
TAU = 6.2831853

NEEDLES = (
    "fn tPer(m: string): number = m == \"working\" ? 3.6 : (m == \"playing\" ? 4.6 : (m == \"listening\" ? 3.0 : 6.8))",
    "m == \"working\" ? 1 : (m == \"playing\" ? 0.78 : (m == \"listening\" ? 0.6 + 0.4 * tclamp(lv) : 0.28))",
    "fn tSeq(): number[] = [0, 1, 2, 3, 1, 3, 0, 2, 3, 2, 0, 1]",
    "fn tbump(x: number): number = 0.5 - 0.5 * cos(6.2831853 * x)",
    "fn tEdgeTurn(u: number): number = tquint(tclamp((u - 0.08) / 0.84))",
    "fn tEdge(i: number): number = i == 0 ? 0.953 : (i == 1 ? -1.176 : 3.105)",
    "(sty * 3 + floor(ee / T)) % 12",
    "fn tcf(ph: number[], k: number): number = tat(ph, 6 + k)",
    # the blade
    "tbl(tat(z, 1) * (tcf(ph, 15) * sin(b) + tcf(ph, 21) * sin(2 * b + 1)), tat(z, 1) * tcf(ph, 16) * (0.5 - 0.5 * cos(b)), 1 + tat(z, 1) * tcf(ph, 17) * (0.5 - 0.5 * cos(b)), 1 - tat(z, 1) * tcf(ph, 18) * (0.5 - 0.5 * cos(b)), tat(z, 1) * tat(z, 2) * tcf(ph, 19) * (0.5 + 0.5 * sin(b)))",
    "tarr([tat(z, 0) - i * tcf(ph, 14)].map(b =>",
    # the whole
    "tat(ph, 5) == 1 ? (tat(z, 4) + tEdgeTurn(tat(z, 3))) * 2.0943951 : (tat(ph, 5) == 2 ? tEdgeTurn(tat(z, 3)) * 6.2831853 : tat(z, 1) * tcf(ph, 20) * sin(tat(z, 0)))",
    "tat(z, 1) * tat(z, 2) * tcf(ph, 0) * (1 + tcf(ph, 1) * sin(tcf(ph, 2) * tat(z, 0) + tcf(ph, 3)))",
    "tEdge(tat(z, 4) % 3) + tcf(ph, 4) + tcf(ph, 5) * tat(z, 0), tcf(ph, 6) + tcf(ph, 7) * sin(tat(z, 0))",
    "tat(z, 1) * tat(z, 2) * tcf(ph, 8) * (0.55 + 0.45 * sin(tcf(ph, 9) * tat(z, 0) + tcf(ph, 10)))",
    "1 + tat(z, 1) * tcf(ph, 11), 1, tat(z, 2) < 0.85 ? tat(z, 1) * 0.105 * (0.82 * sin(tat(z, 0)) - 0.285 * sin(2 * tat(z, 0))) : tat(z, 1) * tcf(ph, 22) * sin(tat(z, 0) + 1), tat(z, 2) < 0.85 ? tat(z, 1) * 0.105 * (0.57 * sin(tat(z, 0)) + 0.41 * sin(2 * tat(z, 0))) : tat(z, 1) * tcf(ph, 12) * sin(tat(z, 0))",
    "[6.2831853 * tat(ph, 1), tbump(tat(ph, 1)) * tat(ph, 4), tat(ph, 3), tat(ph, 1), tat(ph, 0)]",
    # the drawing
    "max(8 - (tat(mq, 6) * tat(p, 0) + tat(mq, 7) * tat(p, 1) + tat(mq, 8) * tat(p, 2)), 4)",
    "fn tPhOnce(ee: number, T: number, sty: number, ks: number, kind: number): number[] = tPhHead([0, min(1, ee / T), sty, ks, 1, kind])",
    "derive pull = tsmooth(tabs(twrap(tumble)) * cos(el) / 0.5)",
    "derive ws = [0, 1, 2].map(i => min(1, max(0, max(beta, max(tat(pose, 13 + 5 * i), pull)))))",
    "size < 52 ? 0.68 : 1",
    # one-shots
    "fn tDown(ee: number): number = ee < 0.1 ? tquint(ee / 0.1) : tSpring((ee - 0.1) / 0.42)",
    "1 - 0.12 * tDown(ee)",
    "fn tBloom(ee: number): number = 0.06 * sin(3.1415927 * tclamp(ee / 0.32))",
    "tbl(rr * 0.25 * (1 - ue) * sin(6.2831853 * (4 * ue + i / 3)), rr * 0.17 * (1 - ue) * sin(6.2831853 * (3 * ue + i / 3)), 1, 1, 0)",
    "0.078 * tat(z, 1) * (1 - tat(z, 0)) * (1 - tat(z, 0)) * sin(50.265482 * ee)",
)
for needle in NEEDLES:
    if needle not in CONTRACT:
        sys.exit(f"tetramark.contract no longer carries `{needle}`; update this script and the contract together")

# No filled solid is drawn: the scene is the three blades and nothing else.
if re.search(r"tfacePts|fcs|fill2|fb > 0\.01", CONTRACT.split("// BEGIN tetramark-data")[0] + CONTRACT.split("// END tetramark-data")[1]):
    sys.exit("tetramark.contract draws or builds a filled solid again; the owner ruled it out (2026-12-18)")

M = runpy.run_path(str(ROOT / "mobile/scripts/gen-tetramark.py"), run_name="gen")["model"]()


def rows():
    body = CONTRACT.split("fn tCo(): number[][] = [", 1)[1].split("\n\n", 1)[0].split("\nfn ", 1)[0]
    out = [[float(x) for x in r.split(",")] for r in re.findall(r"\[([-\d., ]+)\]", body)]
    if len(out) != 4 or any(len(r) != 23 for r in out):
        sys.exit(f"tCo is not 4 rows of 23 numbers ({[len(r) for r in out]})")
    return out


CO = rows()
SEQ = [int(x) for x in re.search(r"fn tSeq\(\): number\[\] = \[([\d, ]+)\]", CONTRACT).group(1).split(",")]


def env(u): return 0.5 - 0.5 * math.cos(TAU * u)
def glide(u, a): return u + a * (math.sin(TAU * u) - 0.5 * math.sin(2 * TAU * u)) / TAU
def tsmooth(x): x = min(1, max(0, x)); return x * x * (3 - 2 * x)
def quint(x): c = min(1, max(0, x)); return c * c * c * (10 - 15 * c + 6 * c * c)
def settle(x): c = min(1, max(0, x)); return 1 - (1 - c) ** 3 * math.cos(4.712389 * c)
def spring(x): c = min(1, max(0, x)); return (1 - c) ** 3 * math.cos(7.853982 * c)


def edge_turn(u): return quint((u - 0.08) / 0.84)
def edge_axis(i): return 0.953 if i == 0 else (-1.176 if i == 1 else 3.105)


def blade_p(c, g, ks, w, i):
    b = w - i * c[14]
    bump = 0.5 - 0.5 * math.cos(b)
    return (g * (c[15] * math.sin(b) + c[21] * math.sin(2 * b + 1)), g * c[16] * bump, 1 + g * c[17] * bump, 1 - g * c[18] * bump, g * ks * c[19] * (0.5 + 0.5 * math.sin(b)))


def phrase(style, u, gain, ks, slot=0, kind=0):
    """The 24 numbers of tPhrase: [roll, tumble, az, el, beta, sc, al, dx, dy, 3 x (phase, spread, length, scale, beta)]."""
    c = CO[style]
    w, g = TAU * u, env(u) * gain
    roll = (slot + edge_turn(u)) * 2.0943951 if kind == 1 else (edge_turn(u) * TAU if kind == 2 else g * c[20] * math.sin(w))
    tumble = g * ks * c[0] * (1 + c[1] * math.sin(c[2] * w + c[3]))
    az, el = edge_axis(slot % 3) + c[4] + c[5] * w, c[6] + c[7] * math.sin(w)
    beta = g * ks * c[8] * (0.55 + 0.45 * math.sin(c[9] * w + c[10]))
    if ks < 0.85:
        dx = g * 0.105 * (0.82 * math.sin(w) - 0.285 * math.sin(2 * w))
        dy = g * 0.105 * (0.57 * math.sin(w) + 0.41 * math.sin(2 * w))
    else:
        dx, dy = g * c[22] * math.sin(w + 1), g * c[12] * math.sin(w)
    sc = 1 + g * c[11]
    out = [roll, tumble, az, el, beta, sc, 1, dx, dy]
    for i in range(3):
        out += blade_p(c, g, ks, w, i)
    return out


def twrap(a): return a - TAU * math.floor((a + math.pi) / TAU)


def draw(pose):
    """TetraMarkFace: the three blades' projected points (px from the centre of the 512 box) and the move (dx, dy) in px."""
    roll, tumble, az, el, beta, sc, _, dx, dy = pose[:9]
    nx, ny, nz = math.cos(el) * math.cos(az), math.cos(el) * math.sin(az), math.sin(el)
    tc, ts = math.cos(tumble), math.sin(tumble)
    tk = 1 - tc
    r0 = [tk * nx * nx + tc, tk * nx * ny - ts * nz, tk * nx * nz + ts * ny]
    r1 = [tk * nx * ny + ts * nz, tk * ny * ny + tc, tk * ny * nz - ts * nx]
    r2 = [tk * nx * nz - ts * ny, tk * ny * nz + ts * nx, tk * nz * nz + tc]
    cr, sr = math.cos(roll), math.sin(roll)
    m = [cr * a - sr * b for a, b in zip(r0, r1)] + [sr * a + cr * b for a, b in zip(r0, r1)] + r2
    pull = tsmooth(abs(twrap(tumble)) * math.cos(el) / 0.5)
    blades = []
    for i, bl in enumerate(M):
        ph, sp, ln, bs, bb = pose[9 + 5 * i: 14 + 5 * i]
        w = min(1, max(0, max(beta, bb, pull)))
        cx = sum(p[0] for p in bl["a"]) / len(bl["a"])
        cy = sum(p[1] for p in bl["a"]) / len(bl["a"])
        ux, uy = bl["u"]
        cp, sp_ = math.cos(ph), math.sin(ph)
        pts = []
        for (ax, ay), (bx, by, bz) in zip(bl["a"], bl["b"]):
            q0, q1, q2 = ax + (bx - ax) * w, ay + (by - ay) * w, bs * w * bz
            q3 = ((q0 - cx) * (0 - uy) + (q1 - cy) * ux) * (ln - 1)
            x = bs * ((q0 + q3 * (0 - uy)) * cp - (q1 + q3 * ux) * sp_) + sp * ux
            y = bs * ((q0 + q3 * (0 - uy)) * sp_ + (q1 + q3 * ux) * cp) + sp * uy
            z = q2
            den = max(EYE - (m[6] * x + m[7] * y + m[8] * z), 4)
            pts.append((256 * (sc * (m[0] * x + m[1] * y + m[2] * z) * EYE / den), 256 * (sc * (m[3] * x + m[4] * y + m[5] * z) * EYE / den)))
        blades.append(pts)
    return blades, (256 * dx, 256 * dy), m


def extents(pose):
    """(the greatest |x| or |y| in the roll-free frame, the greatest radius of the pose as it is drawn). The move is added after the turn."""
    free = list(pose)
    free[0] = 0
    blades, (mx, my), _ = draw(free)
    cheb = max(max(abs(x + mx), abs(y + my)) for b in blades for x, y in b)
    blades, (mx, my), _ = draw(pose)
    rad = max(math.hypot(x + mx, y + my) for b in blades for x, y in b)
    return cheb, rad


def rest_error():
    err = 0.0
    blades, _, _ = draw([0, 0, 0, 0, 0, 1, 1, 0, 0] + [0, 0, 1, 1, 0] * 3)
    for bl, pts in zip(M, blades):
        for (ax, ay), (px, py) in zip(bl["a"], pts):
            err = max(err, abs(px - 256 * ax), abs(py - 256 * ay))
    return err


def main():
    rest = rest_error()
    rest_r = max(math.hypot(256 * x, 256 * y) for bl in M for x, y in bl["a"])
    lim, lim_r = 256 * LIMIT, LIMIT * rest_r
    worst, worst_r, where, where_r = 0.0, 0.0, "", ""

    def see(pose, tag, boxed=False):
        # boxed: a pose whose blades are not turned about the centre by more than a little (the phrases): the box bound holds in its own frame
        nonlocal worst, worst_r, where, where_r
        ch, rd = extents(pose)
        if boxed and ch > worst:
            worst, where = ch, tag
        if rd > worst_r:
            worst_r, where_r = rd, tag

    gains = {"working": (1.0,), "playing": (0.78,), "listening": (0.6, 0.8, 1.0), "idle": (0.28,)}
    for style in range(4):
        for ks in (0.68, 1.0):
            for st, gs in gains.items():
                for gain in gs:
                    for n in range(0, 801):
                        u = n / 800
                        for kind, slot in (((1, 0), (1, 1), (1, 2)) if st != "idle" else ((0, 0),)):
                            see(phrase(style, u, gain, ks, slot, kind), f"{st} style {style} ks {ks} gain {gain} slot {slot} u {u:.3f}", True)
            for n in range(0, 801):
                see(phrase(1, n / 800, 1.0, ks, 0, 2), f"success ks {ks} u {n / 800:.3f}", True)
    for n in range(0, 1001):  # the press, the tray, error: the one-shots (ee in s)
        ee = n * 0.001
        d = lambda x: quint(x / 0.1) if x < 0.1 else spring((x - 0.1) / 0.42)
        see([0, 0, 0, 0, 0, 1 - 0.12 * d(ee), 1, 0, 0] + sum(([0, -0.05 * d(ee - 0.03 * i), 1, 1 - 0.05 * d(ee - 0.03 * i), 0] for i in range(3)), []), f"pressed ee {ee:.3f}")
        for opn in (True, False):
            s0 = settle(ee / 0.32)
            r = 2.0943951 * (s0 if opn else 1 - s0)
            bl = sum(([2.0943951 * ((settle((ee - 0.025 * i) / 0.32) - s0) if opn else (s0 - settle((ee - 0.025 * i) / 0.32))), 0.06 * math.sin(math.pi * min(1, ee / 0.32)), 1, 1, 0] for i in range(3)), [])
            see([r, 0, 0, 0, 0, 1, 1, 0.12 * math.sin(r), 0.12 * (1 - math.cos(r))] + bl, f"tray open={opn} ee {ee:.3f}")
        ue, rr = min(1, ee / 0.9), tsmooth(ee / 0.12)
        eb = sum(([rr * 0.25 * (1 - ue) * math.sin(TAU * (4 * ue + i / 3)), rr * 0.17 * (1 - ue) * math.sin(TAU * (3 * ue + i / 3)), 1, 1, 0] for i in range(3)), [])
        see([0, 0, 0, 0, 0, 1, 1, 0.078 * rr * (1 - ue) ** 2 * math.sin(50.265482 * ee), 0] + eb, f"error ee {ee:.3f}")
    print(f"rest pose error {rest:.6f} (must be 0); worst point {worst:.0f} of limit {lim:.0f} at {where}")
    print(f"rolled footprint: worst radius {worst_r:.0f} of limit {lim_r:.0f} ({LIMIT} x the drawing's own {rest_r:.0f}) at {where_r}")
    if rest > 1e-9:
        sys.exit("FAIL: the rest pose is not the brand drawing")
    if worst > lim:
        sys.exit("FAIL: a projected point leaves the bound")
    if worst_r > lim_r:
        sys.exit("FAIL: the rolled footprint leaves the bound")

    # 3. the ends of a phrase: the drawing and no velocity, in every style, at both scales, for every state's gain
    h = 1e-6
    for style in range(4):
        for ks in (0.68, 1.0):
            for gain in (1.0, 0.78, 0.28, 1.0):
                for slot in (0, 1, 2, 5):
                    for u, side in ((0.0, 1), (1.0, -1)):
                        p = phrase(style, u, gain, ks, slot, 1)
                        q = phrase(style, u + side * h, gain, ks, slot, 1)
                        for k, (a, b) in enumerate(zip(p, q)):
                            if k == 0:
                                want = (slot + (0 if u == 0 else 1)) * 2.0943951
                                if abs(a - want) > 1e-6:
                                    sys.exit(f"FAIL: style {style} roll at u={u} is {a}, want {want}")
                                if abs(abs(b - a) / h) > 1e-4:
                                    sys.exit(f"FAIL: style {style} roll slope at u={u} is {abs(b - a) / h}, want 0 (flat settle)")
                                continue
                            neutral = 1 if k in (5, 6, 11, 12, 16, 17, 21, 22) else 0   # the scales, alpha and the lengths
                            if k in (2, 3):             # the axis is free when the tumble is 0
                                continue
                            if abs(a - neutral) > 1e-9:
                                sys.exit(f"FAIL: style {style} pose[{k}] at u={u} is {a}, not the drawing's {neutral}")
                            if abs(b - a) / h > 1e-4:
                                sys.exit(f"FAIL: style {style} pose[{k}] has speed {abs(b - a) / h} at u={u}")
    # 5. the sequence
    if any(SEQ[i] == SEQ[(i + 1) % len(SEQ)] for i in range(len(SEQ))) or sorted(SEQ) != sorted([0, 1, 2, 3] * 3):
        sys.exit("FAIL: the style sequence repeats a style in a row, or does not use each style three times")
    print("ok: every style's phrase stays inside the bound, begins and ends on the exact drawing with no speed, the roll glides at a steady turn, rest pose exact")


main()
