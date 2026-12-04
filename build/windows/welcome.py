#!/usr/bin/env python3
"""Draws build/windows/welcome.bmp, the picture on the Windows installer's Welcome and
Finish pages (installer.nsi, MUI_WELCOMEFINISHPAGE_BITMAP): the app's icon,
build/appicon.png, centred on the sidebar's colour in the app's light look. NSIS wants
164 by 314 pixels in a 24-bit BMP; without one it shows its own stock picture.

Python's standard library only, so it runs on any computer with Python 3 and nothing
installed, and writes the same bytes each time. scripts/make-icon.sh runs it after
remaking the icon; run it by hand with python3 build/windows/welcome.py.
"""

import os
import struct
import sys
import zlib

WIDTH, HEIGHT = 164, 314
# The sidebar's colour in the light look, --bg-side in frontend/src/styles/01-tokens.css.
BACKGROUND = (0xF3, 0xF4, 0xF6)
# The icon is drawn at a whole eighth of its 1024 pixels, so each pixel of the picture
# is the average of an 8 by 8 block and needs no other resampling.
SCALE = 8

HERE = os.path.dirname(os.path.abspath(__file__))
SOURCE = os.path.join(HERE, "..", "appicon.png")
TARGET = os.path.join(HERE, "welcome.bmp")


def read_png(path):
    """Returns the width, height and RGBA rows of an 8-bit RGBA PNG without interlacing,
    which is what make-icon.swift writes."""
    with open(path, "rb") as f:
        data = f.read()
    if data[:8] != b"\x89PNG\r\n\x1a\n":
        sys.exit(f"{path}: not a PNG")
    pos, header, idat = 8, None, []
    while pos < len(data):
        (length,) = struct.unpack(">I", data[pos : pos + 4])
        kind, body = data[pos + 4 : pos + 8], data[pos + 8 : pos + 8 + length]
        pos += 12 + length
        if kind == b"IHDR":
            header = struct.unpack(">IIBBBBB", body)
        elif kind == b"IDAT":
            idat.append(body)
        elif kind == b"IEND":
            break
    width, height, depth, colour, _, _, interlace = header
    if (depth, colour, interlace) != (8, 6, 0):
        sys.exit(f"{path}: needs 8-bit RGBA without interlacing, has depth {depth}, colour type {colour}, interlace {interlace}")
    raw = zlib.decompress(b"".join(idat))
    stride, bpp = width * 4, 4
    rows, prev = [], bytearray(stride)
    for y in range(height):
        start = y * (stride + 1)
        kind, line = raw[start], bytearray(raw[start + 1 : start + 1 + stride])
        if kind == 1:
            for i in range(bpp, stride):
                line[i] = (line[i] + line[i - bpp]) & 0xFF
        elif kind == 2:
            for i in range(stride):
                line[i] = (line[i] + prev[i]) & 0xFF
        elif kind == 3:
            for i in range(stride):
                left = line[i - bpp] if i >= bpp else 0
                line[i] = (line[i] + ((left + prev[i]) >> 1)) & 0xFF
        elif kind == 4:
            for i in range(stride):
                a = line[i - bpp] if i >= bpp else 0
                b = prev[i]
                c = prev[i - bpp] if i >= bpp else 0
                p = a + b - c
                pa, pb, pc = abs(p - a), abs(p - b), abs(p - c)
                line[i] = (line[i] + (a if pa <= pb and pa <= pc else b if pb <= pc else c)) & 0xFF
        elif kind != 0:
            sys.exit(f"{path}: unknown filter {kind} on row {y}")
        rows.append(line)
        prev = line
    return width, height, rows


def shrink_onto(rows, width, height, scale, background):
    """Averages each scale by scale block of the icon, colours weighed by their alpha,
    and lays the result over background. Returns rows of (r, g, b)."""
    out = []
    n = scale * scale
    for by in range(height // scale):
        line = []
        block = rows[by * scale : (by + 1) * scale]
        for bx in range(width // scale):
            r = g = b = a = 0
            for row in block:
                for i in range(bx * scale * 4, (bx + 1) * scale * 4, 4):
                    alpha = row[i + 3]
                    r += row[i] * alpha
                    g += row[i + 1] * alpha
                    b += row[i + 2] * alpha
                    a += alpha
            cover = a / (n * 255)
            line.append(tuple(round(c / (n * 255) + bg * (1 - cover)) for c, bg in zip((r, g, b), background)))
        out.append(line)
    return out


def write_bmp(path, pixels):
    """Writes pixels, rows of (r, g, b) from the top, as a 24-bit BMP: rows from the
    bottom, blue first, each padded to four bytes."""
    height, width = len(pixels), len(pixels[0])
    pad = (4 - width * 3 % 4) % 4
    body = bytearray()
    for row in reversed(pixels):
        for r, g, b in row:
            body += bytes((b, g, r))
        body += b"\0" * pad
    header = struct.pack("<2sIHHI", b"BM", 14 + 40 + len(body), 0, 0, 14 + 40)
    info = struct.pack("<IiiHHIIiiII", 40, width, height, 1, 24, 0, len(body), 2835, 2835, 0, 0)
    with open(path, "wb") as f:
        f.write(header + info + body)


def main():
    width, height, rows = read_png(SOURCE)
    icon = shrink_onto(rows, width, height, SCALE, BACKGROUND)
    w, h = len(icon[0]), len(icon)
    if w > WIDTH or h > HEIGHT:
        sys.exit(f"the icon, {w} by {h} pixels at 1/{SCALE}, does not fit {WIDTH} by {HEIGHT}")
    left, top = (WIDTH - w) // 2, (HEIGHT - h) // 2
    picture = [[BACKGROUND] * WIDTH for _ in range(HEIGHT)]
    for y, row in enumerate(icon):
        picture[top + y][left : left + w] = row
    write_bmp(TARGET, picture)
    print(os.path.relpath(TARGET))


if __name__ == "__main__":
    main()
