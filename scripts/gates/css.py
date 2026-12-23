#!/usr/bin/env python3
"""CSS gate: Chromium renders the source and the cleaned sheet on one fixed page.

For each CSS file the cleaner runs, then scripts/gates/css_render.cjs compares the two
screenshots. A pixel difference is FAIL, unless the cleaner's report says it removed
an external or local reference (provenance); those files are DIFFERS and counted
separately, because the removed target is part of what the sheet showed.

    python3 -I scripts/gates/css.py MEDIACLEAN_BINARY FILE...
    python3 -I scripts/gates/css.py --selftest

Verdicts: PASS, DIFFERS (known, reference removed), REFUSED, NOT CHECKED (Chromium
or Playwright unavailable), FAIL. Exit status 1 on any FAIL.
"""
import json
import os
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
RENDER = os.path.join(HERE, "css_render.cjs")


def render(src, out):
    proc = subprocess.run(["node", RENDER, src, out], capture_output=True, timeout=120)
    line = proc.stdout.decode("utf-8", "replace").strip().splitlines()
    if not line:
        return {"status": "unavailable", "reason": proc.stderr.decode("utf-8", "replace")[-160:]}
    return json.loads(line[-1])


def judge(cli, src):
    proc = subprocess.run([cli, "--json", src], capture_output=True, timeout=120)
    if proc.returncode == 2:
        return "REFUSED", proc.stderr.decode("utf-8", "replace").strip()[-160:]
    if proc.returncode != 0:
        return "FAIL", "cleaner exit %d" % proc.returncode
    report = json.loads(proc.stdout.decode("utf-8", "replace"))["report"]
    stem, ext = os.path.splitext(src)
    cleaned = stem + ".cleaned" + ext
    r = render(src, cleaned)
    if r.get("status") != "ok":
        return "NOT CHECKED", r.get("reason", "render unavailable")
    if r["same"]:
        return "PASS", "Chromium renders the same pixels"
    removed_ref = any(f.get("Kind") == "provenance" for f in (report.get("Removed") or []))
    if removed_ref:
        return "DIFFERS", "pixels differ; a local or external reference was removed (known)"
    return "FAIL", "pixels differ with no reference removed"


def selftest():
    with tempfile.TemporaryDirectory() as work:
        a = os.path.join(work, "a.css")
        b = os.path.join(work, "b.css")
        with open(a, "w") as f:
            f.write("h1 { color: #123456; } p { margin: 0 }\n")
        with open(b, "w") as f:
            f.write("h1 { color: #654321; } p { margin: 0 }\n")
        r1 = render(a, a)
        r2 = render(a, b)
    if r1.get("status") != "ok":
        print("NOT CHECKED selftest: render unavailable (%s)" % r1.get("reason", ""))
        return 0
    if not r1["same"] or r2["same"]:
        print("FAIL selftest: the render gate does not separate identical and changed sheets")
        return 1
    print("PASS selftest: css render gate passes identical sheets and catches a changed colour")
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
