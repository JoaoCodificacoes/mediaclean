#!/usr/bin/env python3
"""Pixel gate for HEIC, HEIF and AVIF cleaning, with an independent decoder.

Usage: python3 -I scripts/gates/heif_pixels.py CLEANER FILE...

For each FILE the cleaner runs on a copy. The verdict is:
  PASS          the cleaned file decodes, and its pixels equal the source
  FAIL          the cleaned file does not decode, has another size, or other pixels
  REFUSED       the cleaner refused the file (exit status 2), with its message
  NOT CHECKED   the source does not decode with heif-convert, so nothing is compared

What a viewer shows is compared: libheif (heif-convert) applies irot and imir.
When the source has neither, its Exif orientation is applied the way PIL's
exif_transpose does. The decoder never sees the Exif, so this is the only
place orientation is decided.

Needs heif-convert (libheif), exiftool and Pillow. A missing tool is reported
as NOT CHECKED, never as a pass.
"""
import glob
import os
import shutil
import subprocess
import sys
import tempfile

from PIL import Image

EXIF_OPS = {
    2: Image.Transpose.FLIP_LEFT_RIGHT,
    3: Image.Transpose.ROTATE_180,
    4: Image.Transpose.FLIP_TOP_BOTTOM,
    5: Image.Transpose.TRANSPOSE,
    6: Image.Transpose.ROTATE_270,
    7: Image.Transpose.TRANSVERSE,
    8: Image.Transpose.ROTATE_90,
}


def decode(path, tmp):
    """Decode the primary picture with heif-convert. Returns (image, error)."""
    prefix = os.path.join(tmp, "d")
    for old in glob.glob(prefix + "*"):
        os.remove(old)
    try:
        r = subprocess.run(["heif-convert", path, prefix + ".png"],
                           capture_output=True, text=True, timeout=300)
    except (OSError, subprocess.TimeoutExpired) as e:
        return None, str(e)
    outs = sorted(glob.glob(prefix + "*.png"))
    if r.returncode != 0 or not outs:
        lines = (r.stderr or r.stdout).strip().splitlines()
        return None, (lines[-1] if lines else "no output")
    return Image.open(outs[0]).convert("RGBA"), ""


def exif_orientation(path):
    try:
        r = subprocess.run(["exiftool", "-s3", "-Orientation#", path],
                           capture_output=True, text=True, timeout=60)
    except (OSError, subprocess.TimeoutExpired):
        return None
    v = r.stdout.strip()
    return int(v) if v.isdigit() else None


def has_transforms(path):
    """True when the file has irot or imir, which the decoder applies itself.

    heif-info lists the transformations of the primary picture. If it cannot
    say, the box names are searched instead: that can only report a transform
    that is not there, which makes the gate fail, never pass.
    """
    try:
        r = subprocess.run(["heif-info", path], capture_output=True, text=True, timeout=60)
        lines = r.stdout.splitlines()
        if r.returncode == 0 and "transformations:" in lines:
            block = lines[lines.index("transformations:") + 1:]
            kinds = []
            for line in block:
                if not line.startswith("  "):
                    break
                kinds.append(line.strip())
            return any(k.startswith("angle") or k.startswith("mirror") for k in kinds)
    except (OSError, subprocess.TimeoutExpired):
        pass
    with open(path, "rb") as f:
        data = f.read()
    return b"irot" in data or b"imir" in data


def check(src, out):
    """Compare the decoded pixels of src and out. Returns a verdict string."""
    tmp = tempfile.mkdtemp()
    try:
        a, err = decode(src, tmp)
        if a is None:
            return "NOT CHECKED (source decoder: %s)" % err
        o = exif_orientation(src)
        if o in EXIF_OPS and not has_transforms(src):
            a = a.transpose(EXIF_OPS[o])
        b, err = decode(out, tmp)
        if b is None:
            return "FAIL (output does not decode: %s)" % err
        if a.size != b.size:
            return "FAIL size %s vs %s" % (a.size, b.size)
        return "PASS" if a.tobytes() == b.tobytes() else "FAIL pixels differ"
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def clean_one(cleaner, src):
    """Run the cleaner on a copy of src, then check. Returns (verdict, detail)."""
    tmp = tempfile.mkdtemp()
    try:
        name = os.path.basename(src)
        cp = os.path.join(tmp, name)
        shutil.copy(src, cp)
        r = subprocess.run([cleaner, cp], capture_output=True, text=True, timeout=600)
        stem, ext = os.path.splitext(cp)
        cleaned = "%s.cleaned%s" % (stem, ext)
        if r.returncode == 2:
            return "REFUSED", (r.stderr or r.stdout).strip().replace("\n", " | ")[:300]
        if r.returncode != 0 or not os.path.exists(cleaned):
            return "FAIL (cleaner exit %d)" % r.returncode, (r.stderr or "").strip()[:300]
        return check(src, cleaned), ""
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def main(argv):
    if len(argv) < 3:
        print(__doc__)
        return 1
    cleaner, files = argv[1], argv[2:]
    worst = 0
    for src in files:
        verdict, detail = clean_one(cleaner, src)
        print("%s\t%s\t%s" % (src, verdict, detail))
        if verdict.startswith("FAIL"):
            worst = 1
    return worst


if __name__ == "__main__":
    sys.exit(main(sys.argv))
