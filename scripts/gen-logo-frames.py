#!/usr/bin/env python3
"""Generate the rotating 3D Tether logo Braille frames for setup.sh and setup.ps1.

Mirrors docs/assets/logo-dark.svg as a wire sculpture: a flat chain link with a
looped stem woven through it to form a T. The stem rises in front of the link's
bottom edge and dips behind its top edge, so depth sorting draws the weave (with
a gap where a strand passes in front) at every angle. The mark spins about its
vertical axis and is shaded by depth, projected onto a 20x9 Braille grid with
TrueColor ANSI escapes. Frame 0 faces the viewer; the scripts reuse it as the
static logo.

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

Point = tuple[float, float]
Point3 = tuple[float, float, float]


def line(a: Point, b: Point, n: int = 8) -> list[Point]:
    return [(a[0] + (b[0] - a[0]) * i / n, a[1] + (b[1] - a[1]) * i / n) for i in range(n + 1)]


def arc(c: Point, r: float, a0: float, a1: float, n: int = 24) -> list[Point]:
    """Arc around c from angle a0 to a1 (degrees, y down)."""
    return [
        (c[0] + r * math.cos(math.radians(a0 + (a1 - a0) * i / n)),
         c[1] + r * math.sin(math.radians(a0 + (a1 - a0) * i / n)))
        for i in range(n + 1)
    ]


def cubic(p0: Point, p1: Point, p2: Point, p3: Point, n: int = 24) -> list[Point]:
    out = []
    for i in range(n + 1):
        t = i / n
        u = 1 - t
        out.append((
            u * u * u * p0[0] + 3 * u * u * t * p1[0] + 3 * u * t * t * p2[0] + t * t * t * p3[0],
            u * u * u * p0[1] + 3 * u * u * t * p1[1] + 3 * u * t * t * p2[1] + t * t * t * p3[1],
        ))
    return out


def join(*parts: list[Point]) -> list[Point]:
    out = list(parts[0])
    for part in parts[1:]:
        out.extend(part[1:])
    return out


def lift(pts: list[Point], keys: list[tuple[int, float]]) -> list[Point3]:
    """Give each point a depth, interpolating smoothly between (index, z) keys."""
    out = []
    for i, (x, y) in enumerate(pts):
        for (i0, z0), (i1, z1) in zip(keys, keys[1:]):
            if i0 <= i <= i1:
                t = (i - i0) / (i1 - i0)
                t = t * t * (3 - 2 * t)
                out.append((x, y, z0 + (z1 - z0) * t))
                break
    return out


# Mark geometry in the SVG's 64x64 units (see docs/assets/logo-*.svg); +z is
# towards the viewer.
LEG, LOOP, CROSS, TOP = 8, 24, 24, 24
STRAND = lift(
    join(
        line((39, 29), (39, 42), LEG),
        arc((32.5, 42), 6.5, 0, 180, LOOP),
        cubic((26, 42), (26, 33), (36, 34), (36, 22), CROSS),
        cubic((36, 22), (36, 18), (33, 15), (28, 13), TOP),
    ),
    [
        (0, -4.0),                                # leg starts behind the bottom edge
        (LEG + LOOP // 2, 0.0),
        (LEG + LOOP + CROSS * 2 // 5, 4.0),       # passes in front of the bottom edge
        (LEG + LOOP + CROSS + TOP, -4.0),         # tucks behind the top edge
    ],
)
LINK = lift(
    join(
        line((21, 13), (43, 13), 16),
        arc((43, 21), 8, -90, 90),
        line((43, 29), (21, 29), 16),
        arc((21, 21), 8, 90, 270),
    ),
    [(0, 0.0), (16 + 24 + 16 + 24, 0.0)],
)
MID = (32.0, 30.75, 0.0)  # centre of the mark (x 10..54, y 10..51.5)
STROKE_HALF, GAP_HALF = 3.0, 5.0

SCALE = 0.82
PITCH = 0.18
PC, PS = math.cos(PITCH), math.sin(PITCH)
DEPTH = 22.0  # mark half-width, for normalising z in shading

FAR = (12, 92, 84)       # deep teal for strands at the back
MIDTONE = (45, 212, 191) # teal at the mark's plane, brighter than the tile for dark terminals
NEAR = (190, 250, 240)   # pale teal for strands at the front


def project(p: Point3, theta: float) -> Point3:
    """Spin about the vertical axis, tip slightly forward, add perspective."""
    x, y, z = p[0] - MID[0], p[1] - MID[1], p[2] - MID[2]
    c, s = math.cos(theta), math.sin(theta)
    rx = x * c + z * s
    rz = -x * s + z * c
    ry = y * PC - rz * PS
    fz = y * PS + rz * PC
    persp = 90.0 / (90.0 - fz)
    return (PW / 2.0 + rx * SCALE * persp, PH / 2.0 + ry * SCALE * persp, fz)


def nearest(pts: list[Point3], x: float, y: float, closed: bool) -> tuple[float, float]:
    """(screen distance, depth) of the nearest point on the polyline; butt caps when open."""
    best = (math.inf, 0.0)
    segs = list(zip(pts, pts[1:] + pts[:1])) if closed else list(zip(pts, pts[1:]))
    last = len(segs) - 1
    for i, (a, b) in enumerate(segs):
        dx, dy = b[0] - a[0], b[1] - a[1]
        t = ((x - a[0]) * dx + (y - a[1]) * dy) / (dx * dx + dy * dy or 1e-9)
        if not closed and ((i == 0 and t < 0) or (i == last and t > 1)):
            continue
        t = max(0.0, min(1.0, t))
        dist = math.hypot(x - a[0] - dx * t, y - a[1] - dy * t)
        if dist < best[0]:
            best = (dist, a[2] + (b[2] - a[2]) * t)
    return best


def render_frame(theta: float) -> list[list[tuple[tuple[int, int, int] | None, str]]]:
    """Return H rows, each a list of (rgb_or_None, braille_run) spans."""
    strand = [project(p, theta) for p in STRAND]
    link = [project(p, theta) for p in LINK]
    stroke, gap = STROKE_HALF * SCALE, GAP_HALF * SCALE

    dots = [0] * (PW * PH)
    cell_z = [-math.inf] * (W * H)
    for iy in range(PH):
        for ix in range(PW):
            x, y = ix + 0.5, iy + 0.5
            # The frontmost strand within gap reach owns the dot: it is lit when
            # the dot is on that strand, and a gap when it only grazes its edge.
            hits = [nearest(strand, x, y, False), nearest(link, x, y, True)]
            near = [h for h in hits if h[0] <= gap]
            if not near:
                continue
            dist, z = max(near, key=lambda h: h[1])
            if dist > stroke:
                continue
            dots[iy * PW + ix] = 1
            ci = (iy >> 2) * W + (ix >> 1)
            cell_z[ci] = max(cell_z[ci], z)

    def color(z: float) -> tuple[int, int, int]:
        k = max(-1.0, min(1.0, z / DEPTH))
        end = NEAR if k > 0 else FAR
        return tuple(round(m + (e - m) * abs(k)) for m, e in zip(MIDTONE, end))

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
            col = None if code == 0x2800 else color(cell_z[r * W + c])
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
