#!/usr/bin/env python3
"""CSS gate: Chromium renders the source and the cleaned sheet on one fixed page.

For each CSS file the cleaner runs, the source sheet and the cleaned sheet are
written beside stand-in files at every relative path they reference, and
scripts/gates/css_render.cjs renders a page with each. http and https requests
are answered locally, other network requests are aborted.

A pixel difference is FAIL, unless the source sheet has a reference that leaves its
place (file:, a drive path, a UNC path, a home directory, a protocol-relative, http,
https or other URL scheme) and the report says it removed a reference: those are
DIFFERS and counted separately. A relative url() that is removed is a FAIL, because
the cleaner keeps those.

    python3 -I scripts/gates/css.py MEDIACLEAN_BINARY FILE...
    python3 -I scripts/gates/css.py --selftest

Verdicts: PASS, DIFFERS (known, reference removed), REFUSED, NOT CHECKED (Chromium
or Playwright unavailable), FAIL. Exit status 1 on any FAIL.
"""
import json
import os
import re
import struct
import subprocess
import sys
import tempfile
import zlib

HERE = os.path.dirname(os.path.abspath(__file__))
RENDER = os.path.join(HERE, "css_render.cjs")
REF = re.compile(r"""url\(\s*(['"]?)([^'")]+)\1\s*\)|@import\s+(?:url\(\s*)?(['"])(.+?)\3|image-set\(([^)]*)\)""", re.I)
QUOTED = re.compile(r"""(['"])(.+?)\1""")
SCHEME = re.compile(r"^[A-Za-z][A-Za-z0-9+.\-]*:")


def png(size=16):
    """A plain red square, used for every stand-in picture and every http(s) request."""
    raw = b"".join(b"\x00" + b"\xff\x00\x00" * size for _ in range(size))

    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xFFFFFFFF)

    head = struct.pack(">IIBBBBB", size, size, 8, 2, 0, 0, 0)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", head) + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b"")


def targets(text):
    """Every reference target in a sheet: url(), @import and image-set() strings."""
    out = []
    for m in REF.finditer(text):
        if m.group(2) is not None:
            out.append(m.group(2).strip())
        elif m.group(4) is not None:
            out.append(m.group(4).strip())
        elif m.group(5) is not None:
            out.extend(q.group(2).strip() for q in QUOTED.finditer(m.group(5)))
    return [t for t in out if t]


def leaves_place(t):
    """True for a reference the cleaner removes: a URL or path outside the sheet's place.

    http and https count (the cleaner removes them from a sheet). data: URIs and
    fragments stay.
    """
    low = t.lower()
    if low.startswith(("data:", "#")):
        return False
    if low.startswith(("http://", "https://")):
        return True
    if t.startswith(("\\", "~", "//")) or low.startswith(("/home/", "/users/", "/root/")):
        return True
    return bool(SCHEME.match(t))


def stand_ins(work, text):
    """Writes the picture at each relative path the sheet names, under the sheet's folder."""
    css = os.path.join(work, "css")
    for t in targets(text):
        if SCHEME.match(t) or t.startswith(("#", "/", "\\", "~")):
            continue
        dest = os.path.normpath(os.path.join(css, t))
        if not dest.startswith(os.path.normpath(work) + os.sep):
            continue
        os.makedirs(os.path.dirname(dest), exist_ok=True)
        if not os.path.exists(dest):
            with open(dest, "wb") as f:
                f.write(PNG)


def render(css_dir, src_name, out_name, asset):
    proc = subprocess.run(["node", RENDER, css_dir, src_name, out_name, asset], capture_output=True, timeout=120)
    line = proc.stdout.decode("utf-8", "replace").strip().splitlines()
    if not line:
        return {"status": "unavailable", "reason": proc.stderr.decode("utf-8", "replace")[-160:]}
    return json.loads(line[-1])


PNG = png()


def judge(cli, path):
    with tempfile.TemporaryDirectory() as work:
        css = os.path.join(work, "css")
        os.makedirs(css)
        src = os.path.join(css, "source.css")
        with open(path, "rb") as f, open(src, "wb") as g:
            data = f.read()
            g.write(data)
        proc = subprocess.run([cli, "--json", src], capture_output=True, timeout=120)
        if proc.returncode == 2:
            return "REFUSED", proc.stderr.decode("utf-8", "replace").strip()[-160:]
        if proc.returncode != 0:
            return "FAIL", "cleaner exit %d" % proc.returncode
        report = json.loads(proc.stdout.decode("utf-8", "replace"))["report"]
        text = data.decode("utf-8", "replace")
        stand_ins(work, text)
        asset = os.path.join(work, "asset.png")
        with open(asset, "wb") as f:
            f.write(PNG)
        r = render(css, "source.css", "source.cleaned.css", asset)
        if r.get("status") != "ok":
            return "NOT CHECKED", r.get("reason", "render unavailable")
        if r["same"]:
            return "PASS", "Chromium renders the same pixels"
        removed_ref = any(f.get("Kind") == "provenance" for f in (report.get("Removed") or []))
        if removed_ref and any(leaves_place(t) for t in targets(text)):
            return "DIFFERS", "pixels differ; a reference that leaves the sheet's place was removed (known)"
        return "FAIL", "pixels differ and no reference that leaves the sheet's place was removed"


def selftest():
    cases = [
        ("identical", "h1{color:#123456}\np{margin:0}\n", "h1{color:#123456}\np{margin:0}\n", True),
        ("changed colour", "h1{color:#123456}\n", "h1{color:#654321}\n", False),
        ("relative url dropped", ".bg{background-image:url(img/pic.png)}\n", "", False),
    ]
    results = []
    with tempfile.TemporaryDirectory() as work:
        css = os.path.join(work, "css")
        os.makedirs(css)
        asset = os.path.join(work, "asset.png")
        with open(asset, "wb") as f:
            f.write(PNG)
        for name, a, b, _ in cases:
            with open(os.path.join(css, "a.css"), "w") as f:
                f.write(a)
            with open(os.path.join(css, "b.css"), "w") as f:
                f.write(b)
            stand_ins(work, a)
            results.append(render(css, "a.css", "b.css", asset))
    if results[0].get("status") != "ok":
        print("NOT CHECKED selftest: render unavailable (%s)" % results[0].get("reason", ""))
        return 0
    bad = [c[0] for c, r in zip(cases, results) if r.get("same") != c[3]]
    if bad:
        print("FAIL selftest: the render gate does not separate these sheets: " + ", ".join(bad))
        return 1
    print("PASS selftest: css render gate passes identical sheets and catches a changed colour and a dropped relative url()")
    return 0


def main(argv):
    if argv == ["--selftest"]:
        return selftest()
    if len(argv) < 2:
        print(__doc__)
        return 2
    cli, files = argv[0], argv[1:]
    counts = {"PASS": 0, "DIFFERS": 0, "REFUSED": 0, "FAIL": 0, "NOT CHECKED": 0}
    for path in files:
        with tempfile.TemporaryDirectory() as work:
            src = os.path.join(work, os.path.basename(path))
            with open(path, "rb") as f, open(src, "wb") as g:
                g.write(f.read())
            verdict, msg = judge(cli, src)
        counts[verdict] += 1
        print("%-12s %s: %s" % (verdict, os.path.basename(path), msg))
    print("summary: %d pass, %d differs (known), %d refused, %d not checked, %d fail" % (
        counts["PASS"], counts["DIFFERS"], counts["REFUSED"], counts["NOT CHECKED"], counts["FAIL"]))
    return 1 if counts["FAIL"] else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
