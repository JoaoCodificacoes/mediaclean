#!/usr/bin/env python3
"""Gzip gate: the system gzip and Python's zlib check the cleaned file.

For each cleaned file the gate checks, with tools this project did not write:

- the output is one gzip member: zlib reads one member and nothing is left
  unused after it;
- the header is fixed: FLG is 0 (no name, comment, extra field or header CRC),
  MTIME is 0, and the platform byte is 255;
- `gzip -t` accepts the output with exit status 0;
- the decompressed content equals the source's, unless the cleaner reports
  a removal inside the content (then that content's own gate covers it).

    python3 -I scripts/gates/gzip.py MEDIACLEAN_BINARY FILE...

Verdicts per file: PASS, REFUSED (typed refusal), NOT CHECKED (the source is not
readable by zlib), or FAIL. Exit status 1 on any FAIL. Run with -I.
"""
import gzip
import json
import os
import subprocess
import sys
import tempfile
import zlib


def members_and_content(data):
    """Returns (number of members, content) read by zlib, which says where each ends."""
    content = b""
    rest = data
    members = 0
    while rest:
        d = zlib.decompressobj(16 + zlib.MAX_WBITS)
        content += d.decompress(rest)
        if not d.eof:
            raise zlib.error("member does not end")
        members += 1
        rest = d.unused_data
        if rest and rest[:2] != b"\x1f\x8b":
            return members, content, len(rest)
    return members, content, 0


def check_header(out):
    problems = []
    if out[:2] != b"\x1f\x8b" or out[2] != 8:
        problems.append("not a deflate gzip header")
    if out[3] != 0:
        problems.append("FLG is %d (name, comment, extra or header CRC kept)" % out[3])
    if out[4:8] != b"\x00\x00\x00\x00":
        problems.append("MTIME is not zero")
    if out[9] != 255:
        problems.append("platform byte is %d, not 255" % out[9])
    return problems


def system_gzip_ok(path):
    r = subprocess.run(["gzip", "-t", path], capture_output=True, timeout=60)
    return r.returncode == 0, r.stderr.decode("utf-8", "replace")[:160]


def inner_cleaned(report):
    """True when the report has a removal inside the content, not the gzip layer's own."""
    return any(
        not str(f.get("Location", "")).startswith("gzip ") and
        str(f.get("Location", "")) != "bytes after the gzip members"
        for f in (report.get("Removed") or [])
    )


def check_output(orig, out, report):
    """Returns a list of problems; empty means the output is as expected."""
    try:
        n_src, content_src, trailing_src = members_and_content(orig)
    except zlib.error as e:
        return ["NOT CHECKED: source is not readable by zlib (%s)" % e]
    problems = []
    try:
        n_out, content_out, trailing_out = members_and_content(out)
    except zlib.error as e:
        return ["output is not readable by zlib: %s" % e]
    if n_out != 1:
        problems.append("output has %d members" % n_out)
    if trailing_out:
        problems.append("%d bytes after the output member" % trailing_out)
    problems += check_header(out)
    # Any removal that is not the gzip layer's own means the content was cleaned
    # by its own cleaner, which has its own gate.
    if content_out != content_src and not inner_cleaned(report):
        problems.append("decompressed content changed")
    return problems


def judge(cli, src):
    proc = subprocess.run([cli, "--json", src], capture_output=True, timeout=300)
    if proc.returncode == 2:
        return "REFUSED", "cleaner refused: " + proc.stderr.decode("utf-8", "replace").strip()[-160:]
    if proc.returncode != 0:
        return "FAIL", "cleaner exit %d: %s" % (proc.returncode, proc.stderr.decode("utf-8", "replace")[-160:])
    try:
        report = json.loads(proc.stdout.decode("utf-8", "replace"))["report"]
    except (ValueError, KeyError):
        return "FAIL", "cleaner printed no report"
    stem, ext = os.path.splitext(src)
    cleaned = stem + ".cleaned" + ext
    with open(src, "rb") as f:
        orig = f.read()
    with open(cleaned, "rb") as f:
        out = f.read()
    problems = check_output(orig, out, report)
    if problems and problems[0].startswith("NOT CHECKED"):
        return "NOT CHECKED", problems[0][len("NOT CHECKED: "):]
    inner = inner_cleaned(report)
    ok, err = system_gzip_ok(cleaned)
    if not ok:
        problems.append("gzip -t rejects the output: " + err)
    if problems:
        return "FAIL", "; ".join(problems[:5])
    if inner:
        return "PASS", "one member, fixed header, gzip -t passes; content cleaned by its own gate"
    return "PASS", "one member, fixed header, gzip -t passes, content equal"


def selftest():
    """Bad outputs must fail: a name kept in the header, trailing bytes, a changed content."""
    import io
    buf = io.BytesIO()
    with gzip.GzipFile(filename="name.txt", mode="wb", fileobj=buf, mtime=1234, compresslevel=9) as g:
        g.write(b"<svg/>")
    source = buf.getvalue()

    def gzip_bytes(content):
        out = io.BytesIO()
        with gzip.GzipFile(filename="", mode="wb", fileobj=out, mtime=0, compresslevel=9) as g:
            g.write(content)
        return out.getvalue()

    good = gzip_bytes(b"<svg/>")
    checks = [
        ("clean output passes", check_output(source, good, {"Removed": []}) == []),
        ("header name kept is caught", check_output(source, source, {"Removed": []}) != []),
        ("trailing bytes are caught", check_output(source, good + b"junk", {"Removed": []}) != []),
        ("changed content is caught", check_output(source, gzip_bytes(b"<svg />"), {"Removed": []}) != []),
    ]
    bad = [name for name, ok in checks if not ok]
    for name in bad:
        print("FAIL selftest: %s" % name)
    if not bad:
        print("PASS selftest: gzip gate passes a clean file and catches %d bad outputs" % (len(checks) - 1))
    return 1 if bad else 0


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
