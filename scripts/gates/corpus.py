#!/usr/bin/env python3
"""Cleans every file under a local corpus directory and runs the independent gates.

Usage: python3 -I scripts/gates/corpus.py CORPUS_DIR CLI_BINARY [FILTER]

Each file ends in exactly one state:
  PASS         the cleaner accepted it and every gate that applies passed
  REFUSED      the cleaner refused it (exit 2) with a typed reason
  NOT CHECKED  the cleaner accepted it but a gate could not run (tool missing, or the
               independent decoder already rejects the source)
  FAIL         a gate failed, or the cleaner crashed (any exit other than 0 or 2)

Only PASS counts as a pass. Exit status is 0 when there are no FAIL lines.
"""

import json
import os
import shutil
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
GATES = os.path.join(HERE, "gates.py")

EXT_KIND = {
    "jpg": ("image", "JPEG"), "jpeg": ("image", "JPEG"), "png": ("image", "PNG"),
    "gif": ("image", "GIF"), "webp": ("image", "WEBP"), "bmp": ("image", "BMP"),
    "ppm": ("image", "PNM"), "pgm": ("image", "PNM"), "pbm": ("image", "PNM"), "pnm": ("image", "PNM"),
    "wav": ("media", "WAV"), "aif": ("media", "AIFF"), "aiff": ("media", "AIFF"),
    "flac": ("media", "FLAC"), "mp3": ("media", "MP3"), "aac": ("media", "AAC"),
    "svg": ("text", "SVG"), "svgz": ("text", "SVGZ"),
    "mp4": ("media", "ISO"), "mov": ("media", "ISO"), "m4a": ("media", "ISO"),
    "m4v": ("media", "ISO"), "m4b": ("media", "ISO"), "3gp": ("media", "ISO"),
    "3g2": ("media", "ISO"), "f4v": ("media", "ISO"),
}

# Formats whose output the recovery gate can judge from the file layout.
RECOVER_FMT = {"JPEG", "PNG", "GIF", "WEBP", "WAV", "AIFF", "BMP", "ISO", "FLAC", "PNM"}


def gate(*args):
    """Runs one gate. Returns 0 pass, 1 fail, 2 not checked."""
    r = subprocess.run([sys.executable, "-I", GATES, *args], stdout=subprocess.PIPE,
                       stderr=subprocess.STDOUT, timeout=900)
    return r.returncode, r.stdout.decode("utf-8", "replace").strip().splitlines()[-1:]


def is_mpo(path):
    try:
        from PIL import Image
        with Image.open(path) as im:
            return im.format == "MPO"
    except Exception:
        return False


def clean(cli, src, workdir):
    """Runs the CLI with -json and -include-values, so removed text is in the report.
    Returns (exit code, detected format, output path, stderr, report dict or None)."""
    r = subprocess.run([cli, "-json", "-include-values", src], stdout=subprocess.PIPE,
                       stderr=subprocess.PIPE, timeout=900, cwd=workdir)
    fmt, report = None, None
    if r.returncode == 0:
        try:
            report = json.loads(r.stdout.decode())["report"]
            fmt = report["Format"]
        except (ValueError, KeyError):
            return 1, None, None, r.stderr.decode().strip(), None
    base, ext = os.path.splitext(src)
    out = base + ".cleaned" + ext
    return r.returncode, fmt, out, r.stderr.decode().strip(), report


def removed_values(report):
    """The removed text values the report exposes (at least four characters). A
    removed value must not survive in the output: that is the canary check."""
    vals = []
    for f in (report or {}).get("Removed") or []:
        v = f.get("Value") or ""
        if len(v) >= 4 and v not in vals:
            vals.append(v)
    return vals


def main(argv):
    if len(argv) < 3:
        print(__doc__)
        return 2
    corpus, cli = argv[1], argv[2]
    flt = argv[3] if len(argv) > 3 else ""
    counts = {"PASS": 0, "REFUSED": 0, "NOT CHECKED": 0, "FAIL": 0}
    work = tempfile.mkdtemp(prefix="mc-corpus-")
    try:
        files = []
        for root, _, names in os.walk(corpus):
            for n in names:
                files.append(os.path.join(root, n))
        for src in sorted(files):
            ext = src.rsplit(".", 1)[-1].lower() if "." in src else ""
            if ext not in EXT_KIND or (flt and flt not in src):
                continue
            kind, guess = EXT_KIND[ext]
            d = tempfile.mkdtemp(dir=work)
            local = os.path.join(d, "in." + ext)
            shutil.copy(src, local)
            code, fmt, out, err, report = clean(cli, local, d)
            name = os.path.relpath(src, corpus)
            if code == 2:
                counts["REFUSED"] += 1
                print("REFUSED     %s: %s" % (name, err.splitlines()[0] if err else ""))
                continue
            if code != 0:
                counts["FAIL"] += 1
                print("FAIL        %s: cleaner exit %d %s" % (name, code, err))
                continue
            fmt = fmt or guess
            checks = []
            if kind == "image":
                # An MPO source keeps only its first picture in the output (policy,
                # reported by the cleaner as a removed second picture).
                mpo = is_mpo(local)
                checks.append(("same", ["same", local, out, "image-primary" if mpo else "image"]))
            elif fmt in ("ISO", "FLAC", "WAV", "AIFF", "MP3", "AAC"):
                checks.append(("same", ["same", local, out, "media"]))
            if fmt in RECOVER_FMT:
                checks.append(("recover", ["recover", out, fmt]))
            checks.append(("decodes", ["decodes", out, fmt, local]))
            checks.append(("tags", ["tags", out, fmt]))
            # Canary: every removed value must be gone, raw or inside a stream.
            values = removed_values(report)
            if values:
                checks.append(("canary", ["canary", out] + values))
            # Encoder names: strict unless the cleaner listed encoder text as Kept.
            kept_encoder = any(f.get("Kind") == "encoder_text" for f in (report.get("Kept") or []))
            checks.append(("encoders", ["encoders", out, "allow" if kept_encoder else "strict"]))
            if fmt == "SVG":
                # Chromium renders the source and the output with the network blocked.
                checks.append(("render", ["render", local, out]))
            verdict, notes = "PASS", []
            for label, args in checks:
                rc, last = gate(*args)
                if rc == 1:
                    verdict = "FAIL"
                    notes.append("%s: %s" % (label, last[0] if last else "failed"))
                    break
                if rc == 2:
                    if verdict == "PASS":
                        verdict = "NOT CHECKED"
                    notes.append("%s: %s" % (label, last[0] if last else "not run"))
                elif rc != 0:
                    verdict = "FAIL"
                    notes.append("%s: gate exit %d" % (label, rc))
                    break
            counts[verdict] += 1
            print("%-11s %s [%s]%s" % (verdict, name, fmt, (" " + "; ".join(notes)) if notes else ""))
    finally:
        shutil.rmtree(work, ignore_errors=True)
    print("corpus: %(PASS)d pass, %(REFUSED)d refused, %(NOT CHECKED)d not checked, %(FAIL)d fail" % counts)
    return 1 if counts["FAIL"] else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
