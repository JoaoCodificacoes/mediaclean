#!/usr/bin/env python3
"""Checks that cleaning is idempotent: a second clean of a cleaned file changes
nothing, and a damaged file is refused or cleaned without crashing.

Usage:
  BIN=/path/to/mediaclean python3 -I second_clean.py FILE... [--budget SECONDS]

For each file the cleaner runs on a copy, then on its own output. A member whose
bytes differ between the first and second output, or a member that appears or
disappears, is reported as CHANGED. Exit status is 1 when any file changes, when
the cleaner crashes (internal error or panic in stderr), or when a second clean
refuses a file the first clean accepted. Files that were not reached before the
budget ran out are reported as not run; the gate fails if any file is not run.
"""
import collections
import concurrent.futures as cf
import os
import shutil
import subprocess
import sys
import tempfile
import time
import zipfile


def run(binary, path):
    """Runs the cleaner on a path; returns (returncode, stderr text)."""
    r = subprocess.run([binary, path], capture_output=True, text=True, timeout=120)
    return r.returncode, r.stderr


def members(path):
    """Member name to bytes for a zip package."""
    with zipfile.ZipFile(path) as z:
        return {n: z.read(n) for n in z.namelist() if not n.endswith("/")}


def check(binary, src, budget_end):
    """Returns the verdict for one file."""
    if time.time() > budget_end:
        return "not run"
    ext = src.rsplit(".", 1)[-1]
    with tempfile.TemporaryDirectory() as t:
        a = os.path.join(t, "a." + ext)
        shutil.copy(src, a)
        rc, err = run(binary, a)
        if "internal error" in err or "panic" in err:
            return "CRASH first clean of %s: %s" % (src, err[-120:])
        if rc != 0:
            return "refused"
        first = os.path.join(t, "a.cleaned." + ext)
        b = os.path.join(t, "b." + ext)
        shutil.copy(first, b)
        rc2, err2 = run(binary, b)
        if "internal error" in err2 or "panic" in err2:
            return "CRASH second clean of %s: %s" % (src, err2[-120:])
        if rc2 != 0:
            return "SECOND REFUSED %s: %s" % (src, err2[-120:])
        second = os.path.join(t, "b.cleaned." + ext)
        m1, m2 = members(first), members(second)
        diff = sorted(n for n in set(m1) | set(m2) if m1.get(n) != m2.get(n))
        if diff:
            return "CHANGED %s: %s" % (src, ", ".join(diff[:3]))
        return "stable"


def main(argv):
    budget = 600.0
    if "--budget" in argv:
        i = argv.index("--budget")
        budget = float(argv[i + 1])
        argv = argv[:i] + argv[i + 2:]
    binary = os.environ.get("BIN")
    if not binary:
        print("set BIN to the cleaner binary", file=sys.stderr)
        return 2
    files = argv
    if not files:
        print(__doc__)
        return 2
    budget_end = time.time() + budget
    with cf.ThreadPoolExecutor(2) as ex:
        results = list(ex.map(lambda p: check(binary, p, budget_end), files))
    counts = collections.Counter(r.split(" ", 1)[0] for r in results)
    print("%d files: %s" % (len(files), dict(counts)))
    bad = [r for r in results if r.split(" ", 1)[0] not in ("stable", "refused")]
    for r in bad[:20]:
        print("FAIL", r)
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
