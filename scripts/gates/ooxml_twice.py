#!/usr/bin/env python3
"""Second-clean gate for the Office cleaner.

Cleaning an already cleaned file must give the same bytes. For each OOXML file of
the corpus this runs the cleaner on the input, then on its output, and compares
the two outputs member by member. Verdicts per file:

  stable          the second output has the same members and bytes
  refused         the first clean refused the file (not a second-clean question)
  CHANGED         a member of the second output differs from the first
  SECOND REFUSED  the first output was refused by the cleaner
  CRASH           the cleaner reported an internal error or a panic

The gate fails on CHANGED, SECOND REFUSED or CRASH. With no corpus, the selftest
cleans one generated file twice and checks that the second clean is stable.

Usage:
  ooxml_twice.py run CORPUS CLI
  ooxml_twice.py selftest CLI
"""
import collections
import concurrent.futures
import glob
import io
import os
import shutil
import subprocess
import sys
import tempfile
import zipfile

EXTS = ("docx", "xlsx", "pptx")
MAX_BYTES = 3_000_000  # the same size limit the other OOXML gates use


def members_differ(first, second):
    """The member names of the first zip whose bytes differ in the second, or are missing there."""
    a, b = zipfile.ZipFile(io.BytesIO(first)), zipfile.ZipFile(io.BytesIO(second))
    have = set(b.namelist())
    return [n for n in a.namelist() if n not in have or a.read(n) != b.read(n)]


def clean(cli, path):
    return subprocess.run([cli, path], capture_output=True, text=True, timeout=120)


def check(path, cli):
    """The verdict for one input file, and the path it names."""
    with tempfile.TemporaryDirectory() as t:
        ext = path.rsplit(".", 1)[-1]
        a = os.path.join(t, "a." + ext)
        shutil.copy(path, a)
        r = clean(cli, a)
        if "internal error" in r.stderr or "panic" in r.stderr:
            return "CRASH", path
        if r.returncode != 0:
            return "refused", path
        out = os.path.join(t, "a.cleaned." + ext)
        if not os.path.exists(out):
            return "refused", path
        b = os.path.join(t, "b." + ext)
        shutil.copy(out, b)
        r2 = clean(cli, b)
        if "internal error" in r2.stderr or "panic" in r2.stderr:
            return "CRASH", path
        if r2.returncode != 0:
            return "SECOND REFUSED", path
        out2 = os.path.join(t, "b.cleaned." + ext)
        with open(out, "rb") as f1, open(out2, "rb") as f2:
            diff = members_differ(f1.read(), f2.read())
        if diff:
            return "CHANGED", "%s %s" % (path, ",".join(diff[:3]))
        return "stable", path


def run(corpus, cli):
    if not os.path.isfile(cli) or not os.path.isdir(corpus):
        print("ooxml_twice: NOT CHECKED (no corpus or no binary)")
        return 2
    files = [p for e in EXTS for p in glob.glob(os.path.join(corpus, "**", "*." + e), recursive=True)
             if ".cleaned" not in p and "/run/" not in p and os.path.getsize(p) < MAX_BYTES]
    counts = collections.Counter()
    problems = []
    with concurrent.futures.ThreadPoolExecutor(3) as ex:
        for verdict, detail in ex.map(lambda p: check(p, cli), files):
            counts[verdict] += 1
            if verdict in ("CHANGED", "SECOND REFUSED", "CRASH"):
                problems.append("%s %s" % (verdict, detail))
    print("ooxml_twice: %d files %s" % (len(files), dict(counts)))
    for p in sorted(problems)[:20]:
        print("  " + p)
    failed = bool(problems)
    print("ooxml_twice: " + ("FAIL" if failed else "PASS"))
    return 1 if failed else 0


def minimal_docx():
    """A small Word file with a style id that starts with a digit, in memory."""
    w = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
    parts = {
        "[Content_Types].xml": '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
        '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
        '<Default Extension="xml" ContentType="application/xml"/>'
        '<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>'
        '<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>'
        "</Types>",
        "_rels/.rels": '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
        '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>'
        "</Relationships>",
        "word/_rels/document.xml.rels": '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
        '<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>'
        "</Relationships>",
        "word/document.xml": '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<w:document xmlns:w="%s"><w:body><w:p><w:pPr><w:pStyle w:val="1Dash"/></w:pPr>'
        "<w:r><w:t>Hello</w:t></w:r></w:p></w:body></w:document>" % w,
        "word/styles.xml": '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<w:styles xmlns:w="%s"><w:style w:type="paragraph" w:styleId="1Dash">'
        '<w:name w:val="1Dash"/></w:style></w:styles>' % w,
    }
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as z:
        for name, text in parts.items():
            z.writestr(name, text)
    return buf.getvalue()


def selftest(cli):
    """Cleans a generated file twice; the second clean must be stable, and a changed member must be seen."""
    bad = []
    if not os.path.isfile(cli):
        print("FAIL selftest: no binary at %s" % cli)
        return 1
    with tempfile.TemporaryDirectory() as t:
        src = os.path.join(t, "min.docx")
        with open(src, "wb") as f:
            f.write(minimal_docx())
        verdict, detail = check(src, cli)
        if verdict != "stable":
            bad.append("the generated file is %s (%s), expected stable" % (verdict, detail))
    one = minimal_docx()
    if members_differ(one, one) != []:
        bad.append("equal archives report a change")
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as z:
        z.writestr("word/styles.xml", "changed")
    if "word/styles.xml" not in members_differ(one, buf.getvalue()):
        bad.append("a changed member is not reported")
    for b in bad:
        print("FAIL selftest: " + b)
    if not bad:
        print("PASS selftest: ooxml_twice finds a stable second clean and reports a changed member")
    return 1 if bad else 0


def main(argv):
    if len(argv) == 4 and argv[1] == "run":
        return run(argv[2], argv[3])
    if len(argv) == 3 and argv[1] == "selftest":
        return selftest(argv[2])
    print(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
