#!/usr/bin/env python3
"""TAR gate: Python's tarfile and the system tar check the cleaned archive.

The independent readers are Python's tarfile module and GNU or BSD tar, neither
written by this project. For each archive the gate checks:

- the cleaned archive is read by tarfile (strict: every member's data is read)
  and by the system tar (tar -tf lists it with exit status 0);
- every member has the same name, type, mode, size, link target and content
  as in the source, except a member the cleaner reports as cleaned (its change
  must appear in the report under "member NAME:");
- owner ids and names, modification times and device numbers are zero or empty;
- no PAX record other than path, linkpath and size is present;
- the archive ends with two zero blocks, and its length is a multiple of 10240.

    python3 -I scripts/gates/tar.py MEDIACLEAN_BINARY FILE...

Verdicts per file: PASS, REFUSED (typed refusal), NOT CHECKED (the source is not
readable by tarfile), or FAIL. Exit status 1 on any FAIL. Run with -I.
"""
import hashlib
import io
import json
import os
import subprocess
import sys
import tarfile
import tempfile


def read_members(data):
    """Returns the members of a tar archive as dicts, with their content, read by tarfile."""
    out = []
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:") as t:
        for m in t:
            body = b""
            if m.isreg():
                f = t.extractfile(m)
                body = f.read() if f is not None else b""
            out.append({
                "name": m.name,
                "reg": m.isreg(),
                "dir": m.isdir(),
                "sym": m.issym(),
                "hard": m.islnk(),
                "dev": m.ischr() or m.isblk(),
                "fifo": m.isfifo(),
                "mode": m.mode & 0o7777,
                "size": len(body),
                "link": m.linkname,
                "body": body,
                "uid": m.uid, "gid": m.gid, "uname": m.uname, "gname": m.gname,
                "mtime": m.mtime, "devmajor": m.devmajor, "devminor": m.devminor,
                "pax": dict(m.pax_headers or {}),
            })
    return out


def cleaned_members(report):
    """Names of members the cleaner says it cleaned."""
    names = set()
    for f in report.get("Removed") or []:
        loc = f.get("Location", "")
        if loc.startswith("member ") and ": " in loc:
            names.add(loc[len("member "):loc.index(": ")])
    return names


def check_output(orig, out, report):
    """Returns a list of problems; empty means the output is as expected."""
    problems = []
    try:
        a = read_members(orig)
    except (tarfile.TarError, OSError) as e:
        return ["NOT CHECKED: source is not readable by tarfile (%s)" % e]
    try:
        b = read_members(out)
    except (tarfile.TarError, OSError) as e:
        return ["output is not readable by tarfile: %s" % e]
    if len(a) != len(b):
        return ["member count %d became %d" % (len(a), len(b))]
    cleaned = cleaned_members(report)
    for x, y in zip(a, b):
        if x["name"] != y["name"]:
            problems.append("name %r became %r" % (x["name"], y["name"]))
            continue
        for key in ("reg", "dir", "sym", "hard", "dev", "fifo", "mode", "size", "link"):
            if x[key] != y[key]:
                problems.append("%s: %s changed" % (x["name"], key))
        if x["body"] != y["body"] and x["name"] not in cleaned:
            problems.append("%s: content changed but was not reported as cleaned" % x["name"])
        if y["uid"] or y["gid"] or y["uname"] or y["gname"]:
            problems.append("%s: owner kept" % y["name"])
        if y["mtime"] != 0:
            problems.append("%s: mtime kept" % y["name"])
        if y["devmajor"] or y["devminor"]:
            problems.append("%s: device numbers kept" % y["name"])
        extra = set(y["pax"]) - {"path", "linkpath", "size"}
        if extra:
            problems.append("%s: PAX records kept: %s" % (y["name"], ", ".join(sorted(extra))))
    if len(out) % 10240 != 0:
        problems.append("output length %d is not a multiple of 10240" % len(out))
    if out[-1024:] != bytes(1024):
        problems.append("output does not end with two zero blocks")
    return problems


def system_tar_lists(path):
    """True when the system tar lists the file with exit status 0."""
    r = subprocess.run(["tar", "-tf", path], capture_output=True, timeout=60)
    return r.returncode == 0, r.stderr.decode("utf-8", "replace")[:200]


def judge(cli, src, work):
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
    ok, err = system_tar_lists(cleaned)
    if not ok:
        problems.append("system tar cannot list the output: " + err)
    if problems:
        return "FAIL", "; ".join(problems[:6])
    return "PASS", "%d members match; system tar lists the output" % len(read_members(out))


def selftest():
    """Good outputs pass; bad outputs must fail (owner kept, unreported change, bad length)."""
    def build(uid, uname, body, pad):
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode="w", format=tarfile.USTAR_FORMAT) as t:
            info = tarfile.TarInfo("a.txt")
            info.size = len(body)
            info.uid = uid
            info.uname = uname
            t.addfile(info, io.BytesIO(body))
        data = buf.getvalue()
        return data + bytes(-len(data) % 10240) if pad else data

    source = build(1000, "someone", b"hello", pad=False)
    clean_out = build(0, "", b"hello", pad=True)
    checks = [
        ("clean output passes", check_output(source, clean_out, {"Removed": []}) == []),
        ("owner kept is caught", check_output(source, build(1000, "someone", b"hello", pad=True), {"Removed": []}) != []),
        ("unreported content change is caught", check_output(source, build(0, "", b"HELLO", pad=True), {"Removed": []}) != []),
        ("reported content change passes", check_output(source, build(0, "", b"HELLO", pad=True),
                                                        {"Removed": [{"Location": "member a.txt: x"}]}) == []),
        ("length not a record is caught", check_output(source, clean_out + b"x", {"Removed": []}) != []),
    ]
    bad = [name for name, ok in checks if not ok]
    for name in bad:
        print("FAIL selftest: %s" % name)
    if not bad:
        print("PASS selftest: tar gate passes a clean archive and catches %d bad outputs" % (len(checks) - 2))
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
            verdict, msg = judge(cli, src, work)
        counts[verdict] += 1
        print("%-12s %s: %s" % (verdict, os.path.basename(path), msg))
    print("summary: %d pass, %d refused, %d not checked, %d fail" % (
        counts["PASS"], counts["REFUSED"], counts["NOT CHECKED"], counts["FAIL"]))
    return 1 if counts["FAIL"] else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
