#!/usr/bin/env python3
"""Per-page pixel gate for TIFF files, with ImageMagick as the independent decoder.

Usage: python3 -I scripts/gates/tiff_pixels.py SOURCE OUTPUT

Every page of SOURCE and OUTPUT is decoded by ImageMagick (convert) to RGBA
bytes at 16 bits per channel; the page count, each page's size and each page's
pixel bytes must match. ImageMagick reads BigTIFF, tiled, JPEG and every
compression that Pillow's libtiff build may refuse, so it covers files the
Pillow frame gate cannot open.

Exit status: 0 identical, 1 different or unreadable output, 2 not checked (the
source is not decodable by ImageMagick, or ImageMagick is missing).
"""
import hashlib
import shutil
import subprocess
import sys


def pages(path):
    """Number of pages, from identify (one line per page)."""
    r = subprocess.run(["identify", "-format", "%w %h\n", path],
                       stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=600)
    if r.returncode != 0:
        return None, r.stderr.decode(errors="replace").strip()
    lines = [ln for ln in r.stdout.decode().splitlines() if ln.strip()]
    return [tuple(int(x) for x in ln.split()) for ln in lines], None


def page_digest(path, index):
    """SHA-256 of one page as 16-bit RGBA, or an error message."""
    r = subprocess.run(["convert", "%s[%d]" % (path, index), "-depth", "16", "RGBA:-"],
                       stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=900)
    if r.returncode != 0 or not r.stdout:
        return None, r.stderr.decode(errors="replace").strip()
    return hashlib.sha256(r.stdout).hexdigest(), None


def main(argv):
    if len(argv) != 3:
        print(__doc__)
        return 2
    if shutil.which("identify") is None or shutil.which("convert") is None:
        print("NOT CHECKED: ImageMagick is not installed")
        return 2
    src, out = argv[1], argv[2]
    a, err = pages(src)
    if a is None:
        print("NOT CHECKED: ImageMagick cannot read the source (%s)" % err)
        return 2
    b, err = pages(out)
    if b is None:
        print("FAIL: ImageMagick cannot read the output (%s)" % err)
        return 1
    if a != b:
        print("FAIL: page layout differs: source %s, output %s" % (a, b))
        return 1
    for i in range(len(a)):
        da, err = page_digest(src, i)
        if da is None:
            print("NOT CHECKED: ImageMagick cannot decode source page %d (%s)" % (i, err))
            return 2
        db, err = page_digest(out, i)
        if db is None:
            print("FAIL: ImageMagick cannot decode output page %d (%s)" % (i, err))
            return 1
        if da != db:
            print("FAIL: page %d pixels differ" % i)
            return 1
    print("PASS: %d page(s) identical under ImageMagick" % len(a))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
