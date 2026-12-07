#!/usr/bin/env python3
"""Generate 3D rotating Tether tetrahedron Braille frames for setup.sh and setup.ps1.

Mirrors docs/assets/logo-dark.svg: central white carbon dot, terracotta Claude bond,
rainbow Antigravity bond, purple-blue Codex wedge, hashed silver 4th bond, and dashed
tetrahedron outer edges projected onto a 20x9 Braille grid with TrueColor ANSI escapes.

Usage:
  python3 scripts/gen-logo-frames.py --preview   # render frame 0 to stdout
  python3 scripts/gen-logo-frames.py --update    # embed frames into setup.sh and setup.ps1
"""

from __future__ import annotations

import argparse
import math
import pathlib
import sys

W, H = 20, 9
PW, PH = W * 2, H * 4
NUM_FRAMES = 12

BITS = (
    (0, 0, 1),
    (0, 1, 2),
    (0, 2, 4),
    (1, 0, 8),
    (1, 1, 16),
    (1, 2, 32),
    (0, 3, 64),
    (1, 3, 128),
)

R = math.sqrt(8.0) / 3.0


def base_v(deg: float) -> tuple[float, float, float]:
    a = math.radians(deg)
    return (R * math.cos(a), 1.0 / 3.0, R * math.sin(a))


VERTS = (
    (0.0, -1.0, 0.0),  # V0: up (Claude terracotta)
    base_v(192.0),     # V1: bottom-left (Antigravity rainbow)
    base_v(70.0),      # V2: bottom-right-front (Codex purple-blue wedge)
    base_v(-50.0),     # V3: mid-right-back (hashed silver bond)
)
EDGES = ((0, 1), (0, 2), (0, 3), (1, 2), (1, 3), (2, 3))

GRADS = {
    "claude": (
        (0.0, 194, 94, 59),    # #c25e3b
        (0.5, 224, 128, 94),   # #e0805e
        (1.0, 246, 178, 146),  # #f6b292
    ),
    "agy": (
        (0.08, 242, 105, 79),  # #f2694f
        (0.28, 239, 195, 72),  # #efc348
        (0.50, 69, 204, 126),  # #45cc7e
        (0.72, 60, 143, 255),  # #3c8fff
        (1.00, 55, 126, 255),  # #377eff
    ),
    "codex": (
        (0.0, 194, 161, 255),  # #c2a1ff
        (0.38, 124, 102, 245), # #7c66f5
        (0.76, 85, 84, 230),   # #5554e6
        (1.0, 71, 117, 245),   # #4775f5
    ),
}

PITCH = 0.43
PC, PS = math.cos(PITCH), math.sin(PITCH)


def sample_grad(stops: tuple[tuple[float, int, int, int], ...], t: float) -> tuple[int, int, int]:
    if t <= stops[0][0]:
        return stops[0][1:]
    for i in range(1, len(stops)):
        if t <= stops[i][0]:
            t0, r0, g0, b0 = stops[i - 1]
            t1, r1, g1, b1 = stops[i]
            k = (t - t0) / (t1 - t0 or 1.0)
            return (
                round(r0 + (r1 - r0) * k),
                round(g0 + (g1 - g0) * k),
                round(b0 + (b1 - b0) * k),
            )
    return stops[-1][1:]


def project(p: tuple[float, float, float], theta: float) -> tuple[float, float, float]:
    x, y, z = p
    c, s = math.cos(theta), math.sin(theta)
    rx = x * c + z * s
    rz = -x * s + z * c
    ry = y * PC + rz * PS
    fz = -y * PS + rz * PC
    persp = 3.4 / (3.4 - fz * 0.55)
    return (PW / 2.0 + rx * 16.4 * persp, PH / 2.0 + 1.4 + ry * 15.8 * persp, fz)


def render_frame(theta: float) -> list[list[tuple[tuple[int, int, int] | None, str]]]:
    """Return H rows, each a list of (rgb_or_None, braille_run) spans."""
    dots = [0] * (PW * PH)
    cell_prio = [-999.0] * (W * H)
    cell_rgb: list[tuple[int, int, int] | None] = [None] * (W * H)

    def plot(x: float, y: float, prio: float, rgb: tuple[int, int, int]) -> None:
        ix, iy = round(x), round(y)
        if ix < 0 or ix >= PW or iy < 0 or iy >= PH:
            return
        dots[iy * PW + ix] = 1
        ci = (iy >> 2) * W + (ix >> 1)
        if prio >= cell_prio[ci]:
            cell_prio[ci] = prio
            cell_rgb[ci] = rgb

    def draw_line(
        a: tuple[float, float, float],
        b: tuple[float, float, float],
        *,
        steps: int = 36,
        dashed: bool = False,
        base_prio: float = 0.0,
        radius: float = 0.0,
        wedge: bool = False,
        rgb: tuple[int, int, int] | None = None,
        color_fn=None,
    ) -> None:
        dx, dy = b[0] - a[0], b[1] - a[1]
        length = math.hypot(dx, dy) or 1.0
        nx, ny = -dy / length, dx / length
        for i in range(steps + 1):
            t = i / steps
            if dashed and (i % 6) >= 3:
                continue
            x = a[0] + dx * t
            y = a[1] + dy * t
            z = a[2] + (b[2] - a[2]) * t
            prio = base_prio + z
            col = color_fn(t, z) if color_fn else rgb
            rad = (0.55 + t * 1.15) if wedge else radius
            plot(x, y, prio, col)
            if rad > 0.4:
                plot(x + nx * rad, y + ny * rad, prio, col)
                plot(x - nx * rad, y - ny * rad, prio, col)
                if rad > 1.05:
                    plot(x + nx * rad * 0.5, y + ny * rad * 0.5, prio, col)
                    plot(x - nx * rad * 0.5, y - ny * rad * 0.5, prio, col)

    o = project((0.0, 0.0, 0.0), theta)
    pts = [project(v, theta) for v in VERTS]

    # 1. Dashed outer tetrahedron edges
    for i, j in EDGES:
        draw_line(
            pts[i],
            pts[j],
            steps=34,
            dashed=True,
            base_prio=0.0,
            color_fn=lambda _t, z: (
                v := round(112 + max(-1.0, min(1.0, z)) * 38),
                v + 6,
                v + 20,
            ),
        )

    # 2. Hashed 4th bond (O -> V3): 5 perpendicular hash ticks
    hdx, hdy = pts[3][0] - o[0], pts[3][1] - o[1]
    hlen = math.hypot(hdx, hdy) or 1.0
    hnx, hny = -hdy / hlen, hdx / hlen
    for k in range(1, 6):
        t = k / 5.4
        cx, cy = o[0] + hdx * t, o[1] + hdy * t
        cz = o[2] + (pts[3][2] - o[2]) * t
        span = 0.85 + t * 1.25
        p1 = (cx - hnx * span, cy - hny * span, cz)
        p2 = (cx + hnx * span, cy + hny * span, cz)
        draw_line(p1, p2, steps=7, base_prio=4.0, rgb=(164, 170, 192))

    # 3. Three colored hero bonds
    draw_line(
        o,
        pts[0],
        steps=38,
        radius=1.05,
        base_prio=10.0,
        color_fn=lambda t, _z: sample_grad(GRADS["claude"], t),
    )
    draw_line(
        o,
        pts[1],
        steps=38,
        radius=1.05,
        base_prio=10.0,
        color_fn=lambda t, _z: sample_grad(GRADS["agy"], t),
    )
    draw_line(
        o,
        pts[2],
        steps=38,
        wedge=True,
        base_prio=10.0,
        color_fn=lambda t, _z: sample_grad(GRADS["codex"], t),
    )

    # 4. White center carbon node
    for oy in (-1, 0, 1):
        for ox in (-1, 0, 1):
            if ox * ox + oy * oy <= 1.5:
                plot(o[0] + ox, o[1] + oy, 30.0, (248, 249, 252))

    rows: list[list[tuple[tuple[int, int, int] | None, str]]] = []
    for r in range(H):
        spans: list[tuple[tuple[int, int, int] | None, str]] = []
        cur_col: tuple[int, int, int] | None = None
        buf: list[str] = []
        for c in range(W):
            code = 0x2800
            for dx, dy, bit in BITS:
                if dots[(r * 4 + dy) * PW + (c * 2 + dx)]:
                    code |= bit
            ch = chr(code)
            col = None if code == 0x2800 else cell_rgb[r * W + c]
            if col != cur_col:
                if buf:
                    spans.append((cur_col, "".join(buf)))
                cur_col = col
                buf = [ch]
            else:
                buf.append(ch)
        if buf:
            spans.append((cur_col, "".join(buf)))
        rows.append(spans)
    return rows


def format_ansi_line(spans: list[tuple[tuple[int, int, int] | None, str]], esc: str) -> str:
    parts: list[str] = []
    has_color = False
    for col, text in spans:
        if col is not None:
            r, g, b = col
            parts.append(f"{esc}[38;2;{r};{g};{b}m{text}")
            has_color = True
        else:
            parts.append(text)
    if has_color:
        parts.append(f"{esc}[0m")
    return "".join(parts)


def generate_sh_block(frames: list[list[list[tuple[tuple[int, int, int] | None, str]]]]) -> str:
    lines = [
        f"LOGO_FRAMES={len(frames)}",
        "",
        "print_logo_frame() {",
        '  case "$1" in',
    ]
    for idx, frame in enumerate(frames):
        lines.append(f"    {idx})")
        for r, spans in enumerate(frame):
            art = format_ansi_line(spans, r"\033")
            if r == 3:
                lines.append(f"      printf '{art}  %s\\033[K\\n' \"$2\"")
            elif r == 4:
                lines.append(f"      printf '{art}  %s\\033[K\\n' \"$3\"")
            elif r == 5:
                lines.append(f"      printf '{art}  %s\\033[K\\n' \"$4\"")
            else:
                lines.append(f"      printf '{art}\\033[K\\n'")
        lines.append("      ;;")
    lines.append("  esac")
    lines.append("}")
    return "\n".join(lines)


def generate_ps1_block(frames: list[list[list[tuple[tuple[int, int, int] | None, str]]]]) -> str:
    lines = [
        "$script:Esc = [char]27",
        "$script:LogoFrames = @(",
    ]
    for idx, frame in enumerate(frames):
        comma = "," if idx + 1 < len(frames) else ""
        lines.append("  @(")
        for r, spans in enumerate(frame):
            art = format_ansi_line(spans, "${script:Esc}")
            rcomma = "," if r + 1 < len(frame) else ""
            lines.append(f'    "{art}"{rcomma}')
        lines.append(f"  ){comma}")
    lines.append(")")
    return "\n".join(lines)


def replace_section(path: pathlib.Path, block: str) -> None:
    begin = "# BEGIN LOGO FRAMES"
    end = "# END LOGO FRAMES"
    text = path.read_text(encoding="utf-8")
    i = text.find(begin)
    j = text.find(end)
    if i == -1 or j == -1 or j < i:
        raise SystemExit(f"{path}: missing {begin} / {end} markers")
    updated = text[: i + len(begin)] + "\n" + block + "\n" + text[j:]
    path.write_text(updated, encoding="utf-8")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--preview", action="store_true", help="print frame 0 to stdout")
    parser.add_argument("--update", action="store_true", help="embed frames into setup.sh and setup.ps1")
    args = parser.parse_args()

    frames = [render_frame(2.0 * math.pi * i / NUM_FRAMES) for i in range(NUM_FRAMES)]

    if args.preview or not args.update:
        for spans in frames[0]:
            print(format_ansi_line(spans, "\033"))

    if args.update:
        scripts_dir = pathlib.Path(__file__).resolve().parent
        replace_section(scripts_dir / "setup.sh", generate_sh_block(frames))
        replace_section(scripts_dir / "setup.ps1", generate_ps1_block(frames))
        print(f"Updated setup.sh and setup.ps1 with {len(frames)} frames.", file=sys.stderr)


if __name__ == "__main__":
    main()
