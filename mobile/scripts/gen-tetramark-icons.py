#!/usr/bin/env python3
"""Generate high-resolution (2048x2048) transparent tetramark icon variants from
mobile/AutoradioLab/assets/appicon/default.png using smooth barycentric pigment
decomposition (preserving original hand-painted brushstrokes and canvas grain).

Outputs:
  - Translucent neutral glass variants (outer yellow rim -> translucent grey,
    red body -> dark translucent, blue strokes -> light translucent)
  - Transparent feathered Rothko original
  - All 14 Choir theme colorways (light + dark where applicable)
  - Preview and contact sheets

Usage:
  python3 mobile/scripts/gen-tetramark-icons.py [--out DIR]
"""
import argparse
import os
from pathlib import Path
import numpy as np
from PIL import Image, ImageDraw, ImageFilter

REPO_ROOT = Path(__file__).resolve().parents[2]
DEFAULT_SRC = REPO_ROOT / "mobile" / "AutoradioLab" / "assets" / "appicon" / "default.png"
DEFAULT_OUT = REPO_ROOT / "mobile" / "AutoradioLab" / "assets" / "appicon" / "variants"

COLORWAYS = [
    ("rothko-triad", "Rothko Triad", None, None, None),
    ("rothko-daylight", "Rothko Daylight", "#F5E5C2", "#A63327", "#116866"),
    ("gzhel-light", "Gzhel Light", "#EBF1FA", "#1B4A9E", "#EDF4FC"),
    ("gzhel-dark", "Gzhel Dark", "#98BDF2", "#13274B", "#6FA9F5"),
    ("lantern-light", "Lantern Light", "#F4E3C9", "#A34315", "#F9EED9"),
    ("lantern-dark", "Lantern Dark", "#DF9A54", "#2C1C11", "#EC9447"),
    ("chrome-pastel", "Chrome Pastel", "#E4F1F9", "#29607A", "#D9EEF8"),
    ("liquid-metal", "Liquid Metal", "#9BB0BE", "#202B38", "#65C5D8"),
    ("depth-light", "Depth Light", "#F5E3F4", "#701858", "#F6D4EB"),
    ("depth-dark", "Depth Dark", "#DE8BC0", "#251532", "#E863B4"),
    ("newsprint-light", "Newsprint Light", "#EBE7DE", "#262523", "#B8342A"),
    ("newsprint-dark", "Newsprint Dark", "#B6B2AA", "#191919", "#E66A5C"),
    ("signal-light", "Signal Light", "#E8E8EC", "#0F2E82", "#F3F5FA"),
    ("signal-dark", "Signal Dark", "#E5C234", "#161618", "#F5D23B"),
]


def hex_rgb(h: str) -> tuple[int, int, int]:
    h = h.lstrip("#")
    return (int(h[0:2], 16), int(h[2:4], 16), int(h[4:6], 16))


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--src", type=Path, default=DEFAULT_SRC)
    parser.add_argument("--out", type=Path, default=DEFAULT_OUT)
    parser.add_argument("--size", type=int, default=2048)
    args = parser.parse_args()

    out_dir = args.out
    themes_dir = out_dir / "themes"
    themes_dir.mkdir(parents=True, exist_ok=True)
    size = args.size

    im = Image.open(args.src).convert("RGB").resize((size, size), Image.Resampling.LANCZOS)
    rgb = np.asarray(im, dtype=np.float32) / 255.0
    r, g, b = rgb[..., 0], rgb[..., 1], rgb[..., 2]

    edge = max(16, int(size * 0.034))
    border_mask = np.zeros((size, size), dtype=bool)
    border_mask[:edge, :] = True
    border_mask[-edge:, :] = True
    border_mask[:, :edge] = True
    border_mask[:, -edge:] = True
    p_yellow = rgb[border_mask].mean(axis=0)

    inset = int(size * 0.107)
    inner_box = np.zeros((size, size), dtype=bool)
    inner_box[inset : size - inset, inset : size - inset] = True
    teal_score = 0.55 * g + 0.45 * b - 0.85 * r
    p_blue = rgb[inner_box & (teal_score >= np.quantile(teal_score[inner_box], 0.94))].mean(axis=0)
    red_score = r - 0.75 * g - 0.75 * b
    p_red = rgb[inner_box & (red_score >= np.quantile(red_score[inner_box], 0.82))].mean(axis=0)

    M = np.stack([p_yellow, p_red, p_blue], axis=1)
    W = np.einsum("ij,hwj->hwi", np.linalg.inv(M), rgb)
    Wp = np.clip(W, 0.0, None)
    Wn = Wp / np.maximum(Wp.sum(axis=-1, keepdims=True), 1e-6)
    w_y, w_r, w_b = Wn[..., 0], Wn[..., 1], Wn[..., 2]

    orig_lum = 0.299 * r + 0.587 * g + 0.114 * b
    blur_r = max(4, int(size * 0.0088))
    lum_smooth = (
        np.asarray(
            Image.fromarray((np.clip(orig_lum, 0, 1) * 255).astype(np.uint8)).filter(
                ImageFilter.GaussianBlur(blur_r)
            ),
            dtype=np.float32,
        )
        / 255.0
    )
    grain_delta = np.clip((orig_lum - lum_smooth) * 0.58, -0.07, 0.07)

    yy, xx = np.mgrid[0:size, 0:size].astype(np.float32)
    half = size / 2.0
    nx = (xx - (half - 0.5)) / half
    ny = (yy - (half - 0.5)) / half
    angle = np.arctan2(ny, nx)
    wobble = (
        0.008 * np.sin(5 * angle + 0.7)
        + 0.005 * np.cos(9 * angle - 1.1)
        + 0.004 * np.sin(13 * angle + 2.3)
    )
    dist = (np.abs(nx) ** 5.2 + np.abs(ny) ** 5.2) ** (1.0 / 5.2) + wobble
    outer_alpha = np.clip((0.985 - dist) / (0.985 - 0.905), 0.0, 1.0)
    outer_alpha = outer_alpha * outer_alpha * (3.0 - 2.0 * outer_alpha)

    def save_translucent(filename: str, c_y, a_y: float, c_r, a_r: float, c_b, a_b: float, feather: bool = True):
        cy = np.array(c_y, dtype=np.float32) / 255.0
        cr = np.array(c_r, dtype=np.float32) / 255.0
        cb = np.array(c_b, dtype=np.float32) / 255.0
        alpha = w_y * a_y + w_r * a_r + w_b * a_b
        pre = (w_y * a_y)[..., None] * cy + (w_r * a_r)[..., None] * cr + (w_b * a_b)[..., None] * cb
        out_rgb = np.clip(pre / np.maximum(alpha[..., None], 1e-5) + grain_delta[..., None], 0.0, 1.0)
        out_a = np.clip(alpha * (outer_alpha if feather else 1.0), 0.0, 1.0)
        rgba = np.dstack([(out_rgb[..., i] * 255).round().astype(np.uint8) for i in range(3)] + [(out_a * 255).round().astype(np.uint8)])
        p = out_dir / filename
        Image.fromarray(rgba, mode="RGBA").save(p, compress_level=6)
        return p

    p_bal = save_translucent(f"tetramark-translucent-{size}.png", (156, 158, 164), 0.38, (24, 24, 28), 0.58, (228, 232, 238), 0.72, True)
    save_translucent(f"tetramark-translucent-soft-{size}.png", (154, 156, 162), 0.25, (28, 28, 32), 0.42, (220, 224, 230), 0.58, True)
    save_translucent(f"tetramark-translucent-square-{size}.png", (156, 158, 164), 0.38, (24, 24, 28), 0.58, (228, 232, 238), 0.72, False)

    orig_rgba = np.dstack([(rgb[..., i] * 255).round().astype(np.uint8) for i in range(3)] + [(outer_alpha * 255).round().astype(np.uint8)])
    Image.fromarray(orig_rgba, mode="RGBA").save(out_dir / f"tetramark-rothko-transparent-{size}.png", compress_level=6)

    rendered = []
    for slug, label, rim_h, body_h, stroke_h in COLORWAYS:
        if rim_h is None:
            out_rgb = rgb.copy()
        else:
            cy = np.array(hex_rgb(rim_h), dtype=np.float32) / 255.0
            cr = np.array(hex_rgb(body_h), dtype=np.float32) / 255.0
            cb = np.array(hex_rgb(stroke_h), dtype=np.float32) / 255.0
            out_rgb = np.clip(w_y[..., None] * cy + w_r[..., None] * cr + w_b[..., None] * cb + grain_delta[..., None], 0.0, 1.0)
        rgba = np.dstack([(out_rgb[..., i] * 255).round().astype(np.uint8) for i in range(3)] + [(outer_alpha * 255).round().astype(np.uint8)])
        p = themes_dir / f"tetramark-{slug}-{size}.png"
        Image.fromarray(rgba, mode="RGBA").save(p, compress_level=6)
        rendered.append((slug, label, p))

    cols, rows, tile, pad = 5, 3, 320, 28
    sheet = Image.new("RGBA", (pad + cols * (tile + pad), pad + rows * (tile + pad + 26)), (34, 36, 42, 255))
    draw = ImageDraw.Draw(sheet)
    for idx, (_slug, label, p) in enumerate((rendered + [("translucent", "Translucent Glass", p_bal)])[:15]):
        ri, ci = divmod(idx, cols)
        x, y = pad + ci * (tile + pad), pad + ri * (tile + pad + 26)
        sheet.alpha_composite(Image.open(p).resize((tile, tile), Image.Resampling.LANCZOS), (x, y))
        draw.text((x + 6, y + tile + 6), label, fill=(230, 232, 238, 255))
    sheet.convert("RGB").save(out_dir / "themes-contact-sheet.png", optimize=True)
    print(f"Generated {len(rendered) + 4} transparent {size}x{size} icons in {out_dir}")


if __name__ == "__main__":
    main()
