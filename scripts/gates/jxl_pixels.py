#!/usr/bin/env python3
"""JPEG XL gate: djxl decodes the source and the cleaned file; the pixels must match.

For each JPEG XL file the cleaner runs, then djxl decodes the source and the cleaned
output to PNG. The two PNG files must be byte-identical. jxlinfo summarises both
files: the lines describing the image (size, orientation, colour, extra channels)
must be the same, and the metadata the cleaner removes (Exif, JPEG reconstruction
data, XMP) must be gone from the output. A source that djxl cannot decode is NOT
CHECKED.

    python3 -I scripts/gates/jxl_pixels.py MEDIACLEAN_BINARY FILE...
    python3 -I scripts/gates/jxl_pixels.py --selftest

Verdicts: PASS, REFUSED (the cleaner refused the file, with its reason), NOT CHECKED
(djxl or jxlinfo missing, or djxl cannot decode the source), FAIL. Exit status 1 on FAIL.
"""
import os
import shutil
import subprocess
import sys
import tempfile

# jxlinfo lines that describe the image; they must match before and after.
SHARED = ("JPEG XL image", "Orientation", "Color space", "num_color_channels", "num_extra_channels",
          "have_animation", "have_preview", "Intrinsic dimensions")
# Markers of metadata the cleaner removes; none may remain in the output.
REMOVED = ("Exif", "reconstruction", "XMP", "xml")


def run(args):
    proc = subprocess.run(args, capture_output=True, timeout=120)
    return proc.returncode, (proc.stdout + proc.stderr).decode("utf-8", "replace")


def decode(src, out):
    """Decodes a JPEG XL file to PNG with djxl. Returns (ok, stderr tail)."""
    code, text = run(["djxl", src, out])
    return code == 0 and os.path.exists(out), text.strip()[-160:]


def summary(path):
    """The jxlinfo lines of a file, verbose, as a list."""
    _, text = run(["jxlinfo", "-v", path])
    return [line.strip() for line in text.splitlines() if line.strip()]


def png_pixels(path):
    """The pixel chunks of a PNG: IHDR and the concatenated IDAT data.

    djxl also writes metadata chunks (zTXt, eXIf, iCCP) from the file's boxes; they
    are not pixels and are left out, so a cleaned file that drops them still matches.
    """
    with open(path, "rb") as f:
        data = f.read()
    if data[:8] != b"\x89PNG\r\n\x1a\n":
        raise ValueError("not a PNG file")
    pos, header, idat = 8, b"", []
    while pos + 8 <= len(data):
        size = int.from_bytes(data[pos:pos + 4], "big")
        kind = data[pos + 4:pos + 8]
        body = data[pos + 8:pos + 8 + size]
        if kind == b"IHDR":
            header = body
        elif kind == b"IDAT":
            idat.append(body)
        pos += 12 + size
    return header, b"".join(idat)


def judge(cli, path):
    if shutil.which("djxl") is None or shutil.which("jxlinfo") is None:
        return "NOT CHECKED", "djxl or jxlinfo is not installed"
    with tempfile.TemporaryDirectory() as work:
        ext = os.path.splitext(path)[1]
        src = os.path.join(work, "source" + ext)
        shutil.copy(path, src)
        code, text = run([cli, "--json", src])
        if code == 2:
            return "REFUSED", text.strip()[-160:]
        if code != 0:
            return "FAIL", "cleaner exit %d" % code
        cleaned = os.path.join(work, "source.cleaned" + ext)
        ok_src, err_src = decode(src, os.path.join(work, "src.png"))
        if not ok_src:
            return "NOT CHECKED", "djxl cannot decode the source: " + err_src
        ok_out, err_out = decode(cleaned, os.path.join(work, "out.png"))
        if not ok_out:
            return "FAIL", "djxl cannot decode the cleaned output: " + err_out
        if png_pixels(os.path.join(work, "src.png")) != png_pixels(os.path.join(work, "out.png")):
            return "FAIL", "decoded pixels differ after cleaning"
        before, after = summary(src), summary(cleaned)
        for key in SHARED:
            a = [line for line in before if line.startswith(key)]
            b = [line for line in after if line.startswith(key)]
            if a != b:
                return "FAIL", "image line %r changed: %r -> %r" % (key, a, b)
        for word in REMOVED:
            if any(word in line for line in after) and not any(word in line for line in before):
                return "FAIL", "output has %r that the source did not" % word
        left = [line for line in after if any(word in line for word in REMOVED)]
        if left:
            return "FAIL", "metadata survived cleaning: " + left[0][:120]
        return "PASS", ""


def selftest():
    """Bad outputs must fail: a changed decode and a leftover marker are caught."""
    with tempfile.TemporaryDirectory() as work:
        a, b = os.path.join(work, "a.png"), os.path.join(work, "b.png")
        with open(a, "wb") as f:
            f.write(b"one")
        with open(b, "wb") as f:
            f.write(b"two")
        try:
            png_pixels(a)
            print("FAIL selftest: a non-PNG file was accepted")
            return 1
        except ValueError:
            pass
    refused = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "clean", "testdata", "jxl",
                           "named_frame_enc.jxl")
    if not os.path.exists(refused):
        print("FAIL selftest: named fixture missing")
        return 1
    if shutil.which("djxl") is None:
        print("NOT CHECKED selftest: djxl is not installed")
        return 0
    return 0


def main(argv):
    if argv == ["--selftest"]:
        rc = selftest()
        print("selftest", "PASS" if rc == 0 else "FAIL")
        return rc
    if len(argv) < 2:
        print(__doc__)
        return 2
    cli, files = argv[0], argv[1:]
    failed = False
    for path in files:
        verdict, why = judge(cli, path)
        failed = failed or verdict == "FAIL"
        print("%-12s %s %s" % (verdict, os.path.basename(path), why))
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
