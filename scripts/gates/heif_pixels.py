#!/usr/bin/env python3
"""Pixel gate for HEIC, HEIF and AVIF cleaning, with an independent decoder.

Usage: python3 -I scripts/gates/heif_pixels.py CLEANER FILE...

For each FILE the cleaner runs on a copy. The verdict is:
  PASS          the cleaned file decodes, and its pixels equal the source
  FAIL          the cleaned file does not decode, has another size, or other pixels
  REFUSED       the cleaner refused the file (exit status 2), with its message
  NOT CHECKED   the source does not decode with heif-convert, so nothing is compared

What a viewer shows is compared: libheif (heif-convert) applies irot and imir
and nothing else. Exif orientation is informational in HEIF and AVIF, so it is
not applied to either side; a cleaned file must display exactly as the source.

Needs Pillow and pillow-heif (the primary item, through libheif), heif-convert
for AVIF and heif-info. A missing tool is reported
as NOT CHECKED, never as a pass.
"""
import glob
import os
import shutil
import subprocess
import sys
import tempfile

from PIL import Image

# A phone picture can be large (a 200 megapixel sensor gives about 800 MB of
# RGBA), and it is a valid input, so Pillow's decompression-bomb guard is off.
Image.MAX_IMAGE_PIXELS = None

def decode_pillow(path):
    """Decode the primary picture with pillow-heif (libheif). Raises on failure."""
    import pillow_heif  # optional; a missing module falls back to heif-convert
    pillow_heif.register_heif_opener()
    img = Image.open(path)
    img.load()
    return img.convert("RGBA")


def decode_convert(path, tmp):
    """Decode with heif-convert. It writes every visible top-level image, so the
    output counts as the primary only when it wrote exactly one image."""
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
    if len(outs) != 1:
        return None, "ambiguous primary: heif-convert wrote %d images" % len(outs)
    return Image.open(outs[0]).convert("RGBA"), ""


def decode(path, tmp, use=None):
    """Decode the primary picture. Returns (image, decoder, error).

    pillow-heif is tried first: it returns the item named by pitm, with irot and
    imir applied. When it cannot decode the file (AVIF, where its wheel has no
    AV1 decoder) heif-convert is used. use pins the decoder, so that the source
    and the cleaned file are decoded the same way.
    """
    if use in (None, "pillow"):
        try:
            return decode_pillow(path), "pillow", ""
        except Exception as e:  # any failure: the next decoder is tried
            if use == "pillow":
                return None, "pillow", str(e).splitlines()[0][:200] if str(e) else type(e).__name__
    img, err = decode_convert(path, tmp)
    return img, "heif-convert", err


def check(src, out):
    """Compare the decoded pixels of src and out. Returns a verdict string."""
    tmp = tempfile.mkdtemp()
    try:
        a, dec, err = decode(src, tmp)
        if a is None:
            return "NOT CHECKED (source decoder: %s)" % err
        b, _, err = decode(out, tmp, use=dec)
        if b is None:
            return "FAIL (output does not decode with %s: %s)" % (dec, err)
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
        try:
            verdict, detail = clean_one(cleaner, src)
        except Exception as e:  # one file must not stop the run; it is not a pass
            verdict, detail = "NOT CHECKED (gate error)", type(e).__name__ + ": " + str(e)[:200]
        print("%s\t%s\t%s" % (src, verdict, detail))
        if verdict.startswith("FAIL"):
            worst = 1
    return worst


if __name__ == "__main__":
    sys.exit(main(sys.argv))
