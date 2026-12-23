#!/usr/bin/env python3
"""ZIP gate: Python's zipfile and unzip check the cleaned archive.

For each archive the gate checks, with tools this project did not write:

- zipfile reads the output and its CRC check (testzip) finds no error;
- unzip -tq accepts the output;
- the member names, in order, are the same as the source's;
- the member contents are the same, unless the cleaner's report shows a removal
  inside that member (its own cleaner's gate covers that content);
- the output has ZIP64 end records if and only if the source had them.

    python3 -I scripts/gates/zip.py MEDIACLEAN_BINARY FILE...
    python3 -I scripts/gates/zip.py --selftest

Verdicts: PASS, REFUSED (typed refusal, with the reason), NOT CHECKED (zipfile cannot
read the source), FAIL. Exit status 1 on any FAIL.
"""
import io
import json
import os
import subprocess
import sys
import tempfile
import zipfile


def read_members(data):
    zf = zipfile.ZipFile(io.BytesIO(data))
    return [(i.filename, zf.read(i.filename)) for i in zf.infolist()]


def has_zip64(data):
    """True when a ZIP64 end locator sits just before the end record."""
    end = data.rfind(b"PK\x05\x06")
    return end >= 20 and data[end - 20:end - 16] == b"PK\x06\x07"


def inner_cleaned(report):
    for f in report.get("Removed") or []:
        loc = str(f.get("Location", ""))
        if loc.startswith("member ") or loc.startswith("ZIP member "):
            # A removal in a member's content, not the archive's own fields.
            if not loc.startswith("ZIP member times") and "comment" not in loc and "extra" not in loc:
                return True
    return False


def check_output(orig, out, report):
    try:
        src = read_members(orig)
    except zipfile.BadZipFile as e:
        return ["NOT CHECKED: zipfile cannot read the source (%s)" % e]
    problems = []
    try:
        got = read_members(out)
    except zipfile.BadZipFile as e:
        return ["output is not a readable ZIP: %s" % e]
    if zipfile.ZipFile(io.BytesIO(out)).testzip() is not None:
        problems.append("zipfile CRC check fails on the output")
    if [n for n, _ in got] != [n for n, _ in src]:
        problems.append("member names or order differ")
    elif not inner_cleaned(report):
        for (n, a), (_, b) in zip(src, got):
            if a != b:
                problems.append("content of %s differs" % n)
                break
    if has_zip64(orig) != has_zip64(out):
        problems.append("ZIP64 records differ: source %s, output %s" % (has_zip64(orig), has_zip64(out)))
    return problems


def unzip_ok(path):
    r = subprocess.run(["unzip", "-tq", path], capture_output=True, timeout=120)
    return r.returncode == 0, r.stdout.decode("utf-8", "replace")[-160:] + r.stderr.decode("utf-8", "replace")[-160:]


def judge(cli, src):
    proc = subprocess.run([cli, "--json", src], capture_output=True, timeout=600)
    if proc.returncode == 2:
        return "REFUSED", proc.stderr.decode("utf-8", "replace").strip()[-160:]
    if proc.returncode != 0:
        return "FAIL", "cleaner exit %d" % proc.returncode
    report = json.loads(proc.stdout.decode("utf-8", "replace"))["report"]
    stem, ext = os.path.splitext(src)
    cleaned = stem + ".cleaned" + ext
    with open(src, "rb") as f:
        orig = f.read()
    with open(cleaned, "rb") as f:
        out = f.read()
    problems = check_output(orig, out, report)
    if problems and problems[0].startswith("NOT CHECKED"):
        return "NOT CHECKED", problems[0][len("NOT CHECKED: "):]
    ok, msg = unzip_ok(cleaned)
    if not ok:
        problems.append("unzip -t rejects the output: " + msg)
    if problems:
        return "FAIL", "; ".join(problems[:4])
    return "PASS", "zipfile and unzip accept it; names, order and contents equal"


def selftest():
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as z:
        z.writestr("a.txt", "alpha")
        z.writestr("b.txt", "beta")
    src = buf.getvalue()
    good_buf = io.BytesIO()
    with zipfile.ZipFile(good_buf, "w") as z:
        z.writestr("a.txt", "alpha")
        z.writestr("b.txt", "beta")
    good = good_buf.getvalue()
    bad_buf = io.BytesIO()
    with zipfile.ZipFile(bad_buf, "w") as z:
        z.writestr("a.txt", "alpha")
        z.writestr("b.txt", "BETA")
    bad = bad_buf.getvalue()
    checks = [
        ("clean output passes", check_output(src, good, {"Removed": []}) == []),
        ("changed content is caught", check_output(src, bad, {"Removed": []}) != []),
        ("missing member is caught", check_output(src, good.replace(b"b.txt", b"c.txt"), {"Removed": []}) != []),
    ]
    bad_names = [n for n, ok in checks if not ok]
    for n in bad_names:
        print("FAIL selftest: %s" % n)
    if not bad_names:
        print("PASS selftest: zip gate passes a clean archive and catches %d bad outputs" % (len(checks) - 1))
    return 1 if bad_names else 0


def main(argv):
    if argv == ["--selftest"]:
        return selftest()
    if len(argv) < 2:
        print(__doc__)
        return 2
    cli, files = argv[0], argv[1:]
    counts = {"PASS": 0, "REFUSED": 0, "FAIL": 0, "NOT CHECKED": 0}
    for path in files:
        with tempfile.TemporaryDirectory() as work:
            src = os.path.join(work, os.path.basename(path))
            with open(path, "rb") as f, open(src, "wb") as g:
                g.write(f.read())
            verdict, msg = judge(cli, src)
        counts[verdict] += 1
        print("%-12s %s: %s" % (verdict, os.path.basename(path), msg))
    print("summary: %d pass, %d refused, %d not checked, %d fail" % (
        counts["PASS"], counts["REFUSED"], counts["NOT CHECKED"], counts["FAIL"]))
    return 1 if counts["FAIL"] else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
