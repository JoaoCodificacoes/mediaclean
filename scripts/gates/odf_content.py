#!/usr/bin/env python3
"""Content gate for OpenDocument files: LibreOffice renders the original and the cleaned file.

Usage: python3 -I scripts/gates/odf_content.py ORIGINAL CLEANED [--hidden]

PASS when both files convert to PDF and have the same page count, the same
extracted text, and the same rendered pixels on every page (rendered at 60 dpi).
Exit 0 PASS, 1 FAIL, 3 NOT CHECKED (LibreOffice, poppler or PIL missing, or the
original does not render). Each conversion uses its own profile directory and a
timeout, so a hung LibreOffice cannot block the gate.
"""

import hashlib
import os
import shutil
import subprocess
import sys
import tempfile

SOFFICE = "/usr/bin/soffice"


def run(cmd, timeout=150):
    return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout, check=False)


def to_pdf(src, work, tag):
    """Converts src to PDF with a private profile. Returns the PDF path or None."""
    profile = os.path.join(work, "profile-" + tag)
    outdir = os.path.join(work, "out-" + tag)
    os.makedirs(outdir)
    copy = os.path.join(work, tag + os.path.splitext(src)[1])
    shutil.copyfile(src, copy)
    try:
        run([SOFFICE, "-env:UserInstallation=file://" + profile, "--headless", "--norestore",
             "--convert-to", "pdf", "--outdir", outdir, copy])
    except subprocess.TimeoutExpired:
        return None
    pdf = os.path.join(outdir, tag + ".pdf")
    return pdf if os.path.exists(pdf) else None


def profile_of(pdf, work, tag):
    """Returns page count, text, and one pixel digest per page."""
    info = run(["pdfinfo", pdf]).stdout.decode("utf-8", "replace")
    pages = 0
    for line in info.splitlines():
        if line.startswith("Pages:"):
            pages = int(line.split()[1])
    text = run(["pdftotext", "-layout", pdf, "-"]).stdout
    prefix = os.path.join(work, "pg-" + tag)
    run(["pdftoppm", "-r", "60", "-png", pdf, prefix])
    from PIL import Image
    digests = []
    for name in sorted(os.listdir(work)):
        if name.startswith("pg-" + tag) and name.endswith(".png"):
            with Image.open(os.path.join(work, name)) as im:
                digests.append(hashlib.sha256(im.convert("RGB").tobytes()).hexdigest())
    return pages, text, digests


def main(argv):
    if len(argv) < 2:
        print("usage: odf_content.py ORIGINAL CLEANED", file=sys.stderr)
        return 1
    orig, clean = argv[0], argv[1]
    if not os.path.exists(SOFFICE) or not shutil.which("pdfinfo") or not shutil.which("pdftoppm"):
        print("NOT CHECKED: LibreOffice or poppler missing")
        return 3
    try:
        import PIL  # noqa: F401
    except ImportError:
        print("NOT CHECKED: PIL missing")
        return 3
    work = tempfile.mkdtemp(prefix="odfgate-")
    try:
        a = to_pdf(orig, work, "orig")
        if a is None:
            print("NOT CHECKED: original does not render in LibreOffice: " + os.path.basename(orig))
            return 3
        b = to_pdf(clean, work, "clean")
        if b is None:
            print("FAIL: cleaned file does not render: " + os.path.basename(clean))
            return 1
        pa, ta, da = profile_of(a, work, "orig")
        pb, tb, db = profile_of(b, work, "clean")
        problems = []
        if pa != pb:
            problems.append("page count %d != %d" % (pa, pb))
        if ta.split() != tb.split():
            problems.append("extracted text differs")
        if da != db:
            diff = [i + 1 for i, (x, y) in enumerate(zip(da, db)) if x != y]
            problems.append("rendered pages differ: %s" % (diff or "count"))
        if problems:
            print("FAIL: %s: %s" % (os.path.basename(orig), "; ".join(problems)))
            return 1
        print("PASS: %s (%d pages, text and rendering identical)" % (os.path.basename(orig), pa))
        return 0
    finally:
        shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
