#!/usr/bin/env python3
"""JPEG 2000 gate: OpenJPEG decodes the source and the cleaned file; the pixels must match.

For each JP2 or raw J2K/J2C file the cleaner runs, then opj_decompress decodes the
source and the cleaned output to PPM. The two PPM files must be byte-identical
(the same size, depth and pixels). A canary planted in the source must not remain
in the output. A source that OpenJPEG cannot decode is NOT CHECKED.

    python3 -I scripts/gates/jp2_pixels.py MEDIACLEAN_BINARY FILE...
    python3 -I scripts/gates/jp2_pixels.py --selftest

Verdicts: PASS, REFUSED (the cleaner refused the file, with its reason), NOT CHECKED
(opj_decompress missing or cannot decode the source), FAIL. Exit status 1 on FAIL.
"""
import os
import shutil
import subprocess
import sys
import tempfile

CANARY = b"CANARY7731"


def decode(src, out):
    """Decodes a JPEG 2000 file to PPM with OpenJPEG. Returns (ok, stderr tail)."""
    proc = subprocess.run(["opj_decompress", "-i", src, "-o", out], capture_output=True, timeout=120)
    err = proc.stdout.decode("utf-8", "replace") + proc.stderr.decode("utf-8", "replace")
    return proc.returncode == 0 and os.path.exists(out), err.strip()[-160:]


def same_pixels(a, b):
    """True when two decoded PPM files are byte-identical."""
    with open(a, "rb") as f, open(b, "rb") as g:
        return f.read() == g.read()


def judge(cli, path):
    if shutil.which("opj_decompress") is None:
        return "NOT CHECKED", "opj_decompress is not installed"
    with tempfile.TemporaryDirectory() as work:
        ext = os.path.splitext(path)[1]
        src = os.path.join(work, "source" + ext)
        shutil.copy(path, src)
        proc = subprocess.run([cli, "--json", src], capture_output=True, timeout=120)
        if proc.returncode == 2:
            return "REFUSED", proc.stderr.decode("utf-8", "replace").strip()[-160:]
        if proc.returncode != 0:
            return "FAIL", "cleaner exit %d" % proc.returncode
        cleaned = os.path.join(work, "source.cleaned" + ext)
        with open(path, "rb") as f:
            original = f.read()
        with open(cleaned, "rb") as f:
            out = f.read()
        if CANARY in original and CANARY in out:
            return "FAIL", "the canary planted in the source is still in the output"
        ok_src, err_src = decode(src, os.path.join(work, "src.ppm"))
        if not ok_src:
            return "NOT CHECKED", "OpenJPEG cannot decode the source: " + err_src
        ok_out, err_out = decode(cleaned, os.path.join(work, "out.ppm"))
        if not ok_out:
            return "FAIL", "OpenJPEG cannot decode the cleaned file: " + err_out
        if same_pixels(os.path.join(work, "src.ppm"), os.path.join(work, "out.ppm")):
            return "PASS", "OpenJPEG decodes identical pixels"
        return "FAIL", "decoded pixels differ"


def selftest():
    if shutil.which("opj_compress") is None or shutil.which("opj_decompress") is None:
        print("NOT CHECKED selftest: OpenJPEG is not installed")
        return 0
    with tempfile.TemporaryDirectory() as work:
        a = os.path.join(work, "a.ppm")
        b = os.path.join(work, "b.ppm")
        with open(a, "wb") as f:
            f.write(b"P6\n4 4\n255\n" + bytes(range(48)))
        with open(b, "wb") as f:
            f.write(b"P6\n4 4\n255\n" + bytes(range(47, -1, -1)))
        ja = os.path.join(work, "a.j2k")
        jb = os.path.join(work, "b.j2k")
        for src, dst in ((a, ja), (b, jb)):
            subprocess.run(["opj_compress", "-i", src, "-o", dst, "-n", "1", "-r", "1"], capture_output=True, timeout=120)
        da, db = os.path.join(work, "da.ppm"), os.path.join(work, "db.ppm")
        ok_a, _ = decode(ja, da)
        ok_b, _ = decode(jb, db)
        if not (ok_a and ok_b):
            print("FAIL selftest: OpenJPEG could not decode the test images")
            return 1
        if not same_pixels(da, da):
            print("FAIL selftest: identical decodes compare as different")
            return 1
        if same_pixels(da, db):
            print("FAIL selftest: different images compare as identical")
            return 1
    print("PASS selftest: OpenJPEG pixel gate accepts identical decodes and rejects different ones")
    return 0


def main(argv):
    if argv == ["--selftest"]:
        return selftest()
    if len(argv) < 2:
        print(__doc__)
        return 2
    cli, files = argv[0], argv[1:]
    counts = {"PASS": 0, "REFUSED": 0, "NOT CHECKED": 0, "FAIL": 0}
    for path in files:
        verdict, msg = judge(cli, path)
        counts[verdict] += 1
        print("%-12s %s: %s" % (verdict, os.path.basename(path), msg))
    print("summary: %d pass, %d refused, %d not checked, %d fail" % (
        counts["PASS"], counts["REFUSED"], counts["NOT CHECKED"], counts["FAIL"]))
    return 1 if counts["FAIL"] else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
