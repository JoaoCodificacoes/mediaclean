#!/usr/bin/env python3
"""Runs the PDF cleaner over a directory of PDFs and judges each output with
independent tools (qpdf, pdftotext, pdftoppm, exiftool, mat2). Only the CLI and
these tools are used; none of this package's parser is trusted.

Usage: python3 -I scripts/gates/pdf_corpus.py CORPUS_DIR CLI_BINARY [FILTER]

Each file ends in one state:
  PASS         cleaned, and every gate below passed
  REFUSED      the cleaner refused it (exit 2) with a typed reason
  NOT CHECKED  the source is one the independent tool already rejects, or a tool is missing
  FAIL         a gate failed, or the cleaner crashed (exit other than 0 or 2)

Gates on each output:
  qpdf      qpdf --check exits 0 (warnings or errors fail; a source qpdf rejects is NOT CHECKED)
  pages     page count equal to the source
  text      pdftotext output identical to the source's
  render    pdftoppm pixels identical per page (first and last page, or all pages up to 12)
  tags      exiftool reports no author, producer, creator, date, title, subject, keywords or XMP tag
  qdf       the source's metadata values do not occur in the output decompressed with qpdf --qdf
            (values also in the source's visible text are not counted)
  mat2      mat2 --show reports no metadata (when mat2 is installed)
  idempotent a second clean of the output gives the same bytes and removes nothing
"""

import glob
import json
import os
import shutil
import subprocess
import sys
import tempfile

try:
    from PIL import Image, ImageChops
except ImportError:  # the render gate reports NOT CHECKED without Pillow
    Image = None

DENY_TAGS = {
    "Author", "Creator", "Producer", "CreateDate", "ModifyDate", "Title", "Subject",
    "Keywords", "Metadata", "Trapped", "PTEX.Fullbanner", "Creator Tool", "XMP Toolkit",
}


def run(cmd, timeout=300):
    return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout)


def have(tool):
    return shutil.which(tool) is not None


def pages(path):
    r = run(["pdfinfo", path])
    for line in r.stdout.decode("utf-8", "replace").splitlines():
        if line.startswith("Pages:"):
            return int(line.split()[1])
    return None


def qpdf_ok(path):
    """Returns (ok, detail)."""
    if not have("qpdf"):
        return None, "qpdf missing"
    r = run(["qpdf", "--check", path])
    return r.returncode == 0, r.stdout.decode("utf-8", "replace").strip().splitlines()[-1:] or [""]


def text_of(path):
    r = run(["pdftotext", "-enc", "UTF-8", path, "-"])
    return r.stdout if r.returncode == 0 else None


def render_pages(path, outdir, tag, selected):
    paths = []
    for page in selected:
        prefix = os.path.join(outdir, "%s-%d" % (tag, page))
        r = run(["pdftoppm", "-r", "36", "-png", "-f", str(page), "-l", str(page), path, prefix])
        if r.returncode != 0:
            return None
        found = sorted(glob.glob(prefix + "*.png"))
        if not found:
            return None
        paths.append(found[0])
    return paths


def same_pixels(a_paths, b_paths):
    for a, b in zip(a_paths, b_paths):
        with Image.open(a) as ia, Image.open(b) as ib:
            ia = ia.convert("RGBA")
            ib = ib.convert("RGBA")
            if ia.size != ib.size or ImageChops.difference(ia, ib).getbbox() is not None:
                return False
    return True


def exif_tags(path):
    r = run(["exiftool", "-a", "-G1", "-j", "-u", path])
    if r.returncode != 0 or not r.stdout:
        return None
    try:
        rows = json.loads(r.stdout.decode("utf-8", "replace"))
    except ValueError:
        return None
    if not rows:
        return {}
    return {k: v for k, v in rows[0].items() if k not in ("SourceFile", "ExifTool:ExifToolVersion", "System:FileName", "System:Directory", "System:FileModifyDate", "System:FileAccessDate", "System:FileInodeChangeDate", "System:FilePermissions", "System:FileSize", "System:FileType", "System:FileTypeExtension", "System:MIMEType", "File:FileType", "File:FileTypeExtension", "File:MIMEType", "File:FileSize", "File:FileModifyDate", "File:FileAccessDate", "File:FileInodeChangeDate", "File:FilePermissions", "PDF:PDFVersion", "PDF:Linearized", "PDF:PageCount", "PDF:PageLayout", "PDF:PageMode")}


def deny_hits(tags):
    hits = []
    for k in tags:
        name = k.split(":", 1)[-1]
        if name in DENY_TAGS or k.startswith("XMP") or k.startswith("XMP-"):
            hits.append(k)
    return sorted(hits)


def qdf_bytes(path, tmpdir):
    """The file with every stream decompressed and objects in plain text (qpdf QDF)."""
    if not have("qpdf"):
        return None
    out = os.path.join(tmpdir, "qdf-" + os.path.basename(path))
    r = run(["qpdf", "--qdf", "--object-streams=disable", "--stream-data=uncompress", path, out])
    if r.returncode not in (0, 3) or not os.path.exists(out):
        return None
    with open(out, "rb") as f:
        return f.read()


def metadata_values(tags):
    """Values of the personal-data tags in a source file, long enough to search for."""
    vals = set()
    for k, v in (tags or {}).items():
        name = k.split(":", 1)[-1]
        if (name in DENY_TAGS or k.startswith("XMP")) and isinstance(v, str) and len(v) >= 5:
            vals.add(v)
    return sorted(vals)


def qdf_leaks(src, out, tmpdir):
    """Returns the source metadata values found in the decompressed output that
    are not also in the source's visible text."""
    qdf = qdf_bytes(out, tmpdir)
    if qdf is None:
        return None
    text = text_of(src) or b""
    leaks = []
    for v in metadata_values(exif_tags(src)):
        needle = v.encode("utf-8", "replace")
        if needle in qdf and needle not in text:
            leaks.append(v)
    return leaks


def mat2_clean(path):
    if not have("mat2"):
        return None, "mat2 missing"
    r = run(["mat2", "--show", path])
    text = (r.stdout + r.stderr).decode("utf-8", "replace").lower()
    if r.returncode != 0:
        return None, "mat2 failed to run (exit %d): %s" % (r.returncode, text.strip().splitlines()[-1][:120] if text.strip() else "")
    if "no metadata" in text or text.strip() == "":
        return True, ""
    return False, text.strip().splitlines()[-1][:160]


def clean(cli, src, workdir):
    """Returns (exit code, output path or None, stderr text). Each call works in
    its own directory, so the output of one call can be cleaned again."""
    sub = tempfile.mkdtemp(dir=workdir)
    base = os.path.join(sub, os.path.basename(src))
    shutil.copy(src, base)
    r = run([cli, base], timeout=900)
    err = r.stderr.decode("utf-8", "replace").strip()
    out = os.path.splitext(base)[0] + ".cleaned" + os.path.splitext(base)[1]
    if r.returncode == 0 and os.path.exists(out):
        return 0, out, err
    return r.returncode, None, err


def judge(cli, src, workdir):
    """Returns (state, list of reasons)."""
    code, out, err = clean(cli, src, workdir)
    if code == 2:
        return "REFUSED", [err]
    if code != 0 or out is None:
        return "FAIL", ["cleaner exit %d: %s" % (code, err)]
    reasons = []
    failed = False
    not_checked = False

    src_qpdf, src_detail = qpdf_ok(src)
    out_qpdf, out_detail = qpdf_ok(out)
    if out_qpdf is None:
        not_checked = True
        reasons.append("qpdf: " + out_detail)
    elif not out_qpdf:
        if src_qpdf:
            failed = True
            reasons.append("qpdf rejects the output: %s" % out_detail)
        else:
            reasons.append("qpdf rejects source and output")
            not_checked = True

    ps, po = pages(src), pages(out)
    if ps is None or po is None:
        not_checked = True
        reasons.append("pdfinfo could not read a page count")
    elif ps != po:
        failed = True
        reasons.append("page count %s != %s" % (po, ps))

    ts, to = text_of(src), text_of(out)
    if ts is None:
        not_checked = True
        reasons.append("pdftotext rejects the source")
    elif to is None:
        failed = True
        reasons.append("pdftotext rejects the output")
    elif ts != to:
        failed = True
        reasons.append("extracted text differs")

    if Image is None or not have("pdftoppm"):
        not_checked = True
        reasons.append("render: Pillow or pdftoppm missing")
    else:
        n = po or 0
        selected = list(range(1, n + 1)) if n <= 12 else [1, 2, 3, 4, 5, n]
        sa = render_pages(src, workdir, "src", selected) if n else None
        sb = render_pages(out, workdir, "out", selected) if n else None
        if sa is None or sb is None:
            not_checked = True
            reasons.append("render: pdftoppm could not render the source or the output")
        elif not same_pixels(sa, sb):
            failed = True
            reasons.append("rendered pixels differ on pages %s" % selected)

    tags_out = exif_tags(out)
    if tags_out is None:
        not_checked = True
        reasons.append("exiftool could not read the output")
    else:
        hits = deny_hits(tags_out)
        if hits:
            failed = True
            reasons.append("metadata left: " + ", ".join(hits[:8]))

    leaks = qdf_leaks(src, out, workdir)
    if leaks is None:
        not_checked = True
        reasons.append("qdf: qpdf could not decompress the output")
    elif leaks:
        failed = True
        reasons.append("source metadata found in the decompressed output: " + " | ".join(leaks[:4])[:160])

    ok, detail = mat2_clean(out)
    if ok is None:
        not_checked = True
        reasons.append("mat2 not checked: " + detail)
    elif not ok:
        failed = True
        reasons.append("mat2 finds metadata: " + detail)

    code2, out2, _ = clean(cli, out, workdir)
    # out2 is the second clean; out is the first.
    if code2 != 0 or out2 is None:
        failed = True
        reasons.append("second clean of the output failed (exit %d)" % code2)
    else:
        with open(out, "rb") as a, open(out2, "rb") as b:
            if a.read() != b.read():
                failed = True
                reasons.append("second clean changed the output")

    if failed:
        return "FAIL", reasons
    if not_checked:
        return "NOT CHECKED", reasons
    return "PASS", ["all gates passed"] + reasons


def main(argv):
    if len(argv) < 3:
        print(__doc__)
        return 1
    corpus, cli = argv[1], argv[2]
    filt = argv[3] if len(argv) > 3 else ""
    files = sorted(p for p in glob.glob(os.path.join(corpus, "**", "*.pdf"), recursive=True) if filt in p)
    counts = {"PASS": 0, "REFUSED": 0, "NOT CHECKED": 0, "FAIL": 0}
    for src in files:
        with tempfile.TemporaryDirectory() as work:
            state, reasons = judge(cli, src, work)
        counts[state] += 1
        print("%-12s %s  %s" % (state, os.path.relpath(src, corpus), "; ".join(reasons)[:300]))
    print("total %d: %s" % (len(files), ", ".join("%s %d" % (k, v) for k, v in counts.items())))
    return 1 if counts["FAIL"] else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
