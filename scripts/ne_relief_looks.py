#!/usr/bin/env python3
"""ne_relief_looks.py — the five small pictures in the relief's panel (shade, ground, traces, slope, height):
one strip, data/ne_relief_looks.webp, embedded by ne_glyph_relx.go. All five show the same piece of ground, made from
the observed-layer peer's tiles with the page's own sums (rxNear, RX_SL, RX_HT).

  python3 scripts/ne_relief_looks.py https://<observed-layer peer> [out.webp [lon lat [px]]]     (needs numpy, pillow)
"""
import io, math, pathlib, re, sys, urllib.request

import numpy as np
from PIL import Image

P = sys.argv[1].rstrip("/") + "/tiles/"
LON, LAT, Z = float((sys.argv[3:4] or [14.5985])[0]), float((sys.argv[4:5] or [47.5372])[0]), 15
W, H, K = 128, 64, int((sys.argv[5:6] or [3])[0])  # one picture; K source pixels to one of ours


def tile(name, z, x, y):
    q = urllib.request.Request(f"{P}{name}/{z}/{x}/{y}.webp", headers={"User-Agent": "umfeld-at/relief-looks"})
    return np.asarray(Image.open(io.BytesIO(urllib.request.urlopen(q, timeout=30).read())).convert("RGBA")).astype(float)


def cut(name, z, w, h):
    """w × h pixels of zoom z round the place"""
    n, r = 2**z, math.radians(LAT)
    fx, fy = (LON + 180) / 360 * n * 512, (1 - math.asinh(math.tan(r)) / math.pi) / 2 * n * 512
    x0, y0 = int(fx - w / 2), int(fy - h / 2)
    X, Y = range(x0 // 512, (x0 + w - 1) // 512 + 1), range(y0 // 512, (y0 + h - 1) // 512 + 1)
    m = np.vstack([np.hstack([tile(name, z, x, y) for x in X]) for y in Y])
    return m[y0 - Y[0] * 512 :, x0 - X[0] * 512 :][:h, :w]


def ramp(v, stops):
    v = np.clip(v, 0, 1) * (len(stops) - 1)
    return np.stack([np.interp(v, range(len(stops)), [s[c] for s in stops]) for c in range(3)], -1)


go = (pathlib.Path(__file__).resolve().parent.parent / "ne_mvt_dem.go").read_text()
HT = [tuple(map(int, m)) for m in re.findall(r"\{(\d+), (\d+), (\d+), 255\}", go.split("var neHeightRamp")[1].split("\n")[0])]


def light(t):
    gy, gx = np.gradient(t)
    return gx + gy


def near(t, g=1.0):  # rxNear + rxInk
    u = 0.5 * t + 0.9 * light(t) * g
    v = np.tanh(u * np.abs(u) / (np.abs(u) + 0.28))[..., None]
    lo, mid, hi = (np.array(c, float) for c in ((52, 58, 74), (208, 205, 196), (255, 253, 243)))
    return np.where(v < 0, mid + (mid - lo) * v, mid + (hi - mid) * v)


def under(c, s, w):  # the shade multiplied over a colour
    return c * (1 - w * (1 - np.clip(s / 180, 0, 1)))[..., None]


def main():
    w, h = W * K, H * K
    S = cut("hillshade-1m", Z, w, h)[..., 0]
    T = (cut("traces-1m", Z, w, h)[..., 0] - 150) / 40
    A = cut("slope-1m", Z, w, h)[..., :3]
    q = 2 ** (Z - 13)
    e = cut("height", 13, w // q + 2, h // q + 2)
    e = Image.fromarray(((e[..., 0] * 65536 + e[..., 1] * 256 + e[..., 2]) / 10 - 10000).astype("float32"))
    e = np.asarray(e.resize((w, h), Image.BICUBIC)).astype(float)
    lo, hi = np.percentile(e, (2, 98))
    f = np.clip((e - lo) / (hi - lo), 0, 1)
    gy, gx = np.gradient(e)
    steep = np.clip(np.hypot(gx, gy) / 2.2, 0, 1)[..., None]  # a land use for the first picture: meadow where flat, wood where steep
    land = np.array((178, 200, 120.0)) * (1 - steep) + np.array((84, 128, 74.0)) * steep
    pics = [under(land, S, 0.8), np.repeat(np.clip(190 + (S - 180) * 1.25, 0, 255)[..., None], 3, 2), under(near(T), S, 0.62), under(A, S, 0.75), under(ramp(f, HT), S, 0.75)]
    strip = Image.fromarray(np.hstack([np.clip(p, 0, 255).astype("uint8") for p in pics]))
    strip = strip.resize((5 * W, H), Image.LANCZOS)
    out = sys.argv[2] if len(sys.argv) > 2 else "data/ne_relief_looks.webp"
    strip.save(out, quality=82, method=6)


main()
