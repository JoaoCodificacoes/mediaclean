#!/usr/bin/env python3
"""Runs the PDF cleaner over a directory of PDFs and judges each output with
independent tools (qpdf, pdftotext, pdftoppm, exiftool). Only the CLI and these
tools are used; none of this package's parser is trusted.

Usage:
  python3 -I scripts/gates/pdf_corpus.py CORPUS_DIR CLI_BINARY [FILTER]
  python3 -I scripts/gates/pdf_corpus.py --selftest

Each file gets two verdicts, so a missing optional tool never hides a required one:
  required  PASS         cleaned, and every required gate below passed
            REFUSED      the cleaner refused it (exit 2) with a typed reason
            NOT CHECKED  the source is one the independent tool already rejects, or a required tool is missing
            FAIL         a required gate failed, or the cleaner crashed (exit other than 0 or 2)
  mat2      PASS | FAIL | NOT CHECKED (mat2 cannot run on this machine, or the file was refused)

Required gates on each output:
  qpdf      qpdf --check exits 0 with no warnings (a source qpdf rejects is NOT CHECKED)
  pages     page count equal to the source
  text      pdftotext output identical to the source's, and no new pdftotext errors
  render    pdftoppm at 72 dpi gives identical RGB pixels on every page (all pages up to 12,
            else pages 1-5 and the last), and the output produces no renderer error
            that the source does not produce (stderr is compared, not ignored)
  tags      exiftool reports no author, producer, creator, date, title, subject, keywords or XMP tag
  qdf       the source's metadata values do not occur in the output decompressed with qpdf --qdf
            (values also in the source's visible text are not counted)
  idempotent a second clean of the output gives the same bytes
"""

import glob
import json
import os
import re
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
RENDER_DPI = 72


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


def error_lines(stderr):
    """The renderer's error lines with offsets and object numbers removed, so the
    same error in the source and the output compares equal."""
    out = set()
    for line in stderr.decode("utf-8", "replace").splitlines():
        if re.search(r"error|warning", line, re.I):
            norm = re.sub(r"\(\d+\)|\d+", "#", line.strip().lower())
            out.add(norm)
    return out


def text_of(path):
    """Returns (text bytes or None, error lines)."""
    r = run(["pdftotext", "-enc", "UTF-8", path, "-"])
    if r.returncode != 0:
        return None, error_lines(r.stderr)
    return r.stdout, error_lines(r.stderr)


def render_pages(path, outdir, tag, selected):
    """Returns (list of PNG paths or None, error lines from pdftoppm)."""
    paths, errs = [], set()
    for page in selected:
        prefix = os.path.join(outdir, "%s-%d" % (tag, page))
        r = run(["pdftoppm", "-r", str(RENDER_DPI), "-png", "-f", str(page), "-l", str(page), path, prefix])
        errs |= error_lines(r.stderr)
        if r.returncode != 0:
            return None, errs
        found = sorted(glob.glob(prefix + "*.png"))
        if not found:
            return None, errs
        paths.append(found[0])
    return paths, errs


def same_pixels(a_paths, b_paths):
    """True when every page pair has the same size and identical RGB values.
    Colour channels are compared explicitly: on RGBA images getbbox() looks only
    at alpha, so it would report opaque pages as identical whatever their colour."""
    for a, b in zip(a_paths, b_paths):
        with Image.open(a) as ia, Image.open(b) as ib:
            ia = ia.convert("RGB")
            ib = ib.convert("RGB")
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
    skip = {"SourceFile", "ExifTool:ExifToolVersion", "PDF:PDFVersion", "PDF:Linearized",
            "PDF:PageCount", "PDF:PageLayout", "PDF:PageMode"}
    return {k: v for k, v in rows[0].items()
            if k not in skip and not k.startswith("System:") and not k.startswith("File:")}


def deny_hits(tags):
    hits = []
    for k in tags:
        name = k.split(":", 1)[-1]
        if name in DENY_TAGS or k.startswith("XMP"):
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
    are not also in the source's visible text, or None when qpdf cannot decompress."""
    qdf = qdf_bytes(out, tmpdir)
    if qdf is None:
        return None
    text = (text_of(src)[0]) or b""
    leaks = []
    for v in metadata_values(exif_tags(src)):
        needle = v.encode("utf-8", "replace")
        if needle in qdf and needle not in text:
            leaks.append(v)
    return leaks


def qpdf_ok(path):
    """Returns (ok or None when qpdf is missing, detail)."""
    if not have("qpdf"):
        return None, "qpdf missing"
    r = run(["qpdf", "--check", path])
    text = (r.stdout + r.stderr).decode("utf-8", "replace").strip().splitlines()
    clean = r.returncode == 0 and not any("warning" in l.lower() for l in text)
    return clean, (text[-1:] or [""])[0]


def mat2_clean(path):
    """Returns (True/False, detail) or (None, reason) when mat2 cannot run here."""
    if not have("mat2"):
        return None, "mat2 missing"
    r = run(["mat2", "--show", path])
    text = (r.stdout + r.stderr).decode("utf-8", "replace").lower()
    if r.returncode != 0:
        last = text.strip().splitlines()[-1][:120] if text.strip() else ""
        return None, "mat2 cannot run here (exit %d): %s" % (r.returncode, last)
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


def compare(src, out, workdir):
    """Runs every required gate that compares the source with the output.
    Returns (failed, not_checked, reasons)."""
    reasons, failed, not_checked = [], False, False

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
            not_checked = True
            reasons.append("qpdf rejects source and output")

    ps, po = pages(src), pages(out)
    if ps is None or po is None:
        not_checked = True
        reasons.append("pdfinfo could not read a page count")
    elif ps != po:
        failed = True
        reasons.append("page count %s != %s" % (po, ps))

    (ts, ets), (to, eto) = text_of(src), text_of(out)
    if ts is None:
        not_checked = True
        reasons.append("pdftotext rejects the source")
    elif to is None:
        failed = True
        reasons.append("pdftotext rejects the output")
    elif ts != to:
        failed = True
        reasons.append("extracted text differs")
    new_text_errors = eto - ets
    if new_text_errors:
        failed = True
        reasons.append("pdftotext reports errors the source does not: " + " | ".join(sorted(new_text_errors))[:160])

    if Image is None or not have("pdftoppm"):
        not_checked = True
        reasons.append("render: Pillow or pdftoppm missing")
    else:
        n = po or 0
        selected = list(range(1, n + 1)) if n <= 12 else [1, 2, 3, 4, 5, n]
        sa, esa = render_pages(src, workdir, "src", selected) if n else (None, set())
        sb, esb = render_pages(out, workdir, "out", selected) if n else (None, set())
        if sa is None or sb is None:
            not_checked = True
            reasons.append("render: pdftoppm could not render the source or the output")
        else:
            new_errors = esb - esa
            if new_errors:
                failed = True
                reasons.append("renderer errors on the output that the source does not have: "
                               + " | ".join(sorted(new_errors))[:200])
            if not same_pixels(sa, sb):
                failed = True
                reasons.append("rendered pixels differ at %d dpi on pages %s" % (RENDER_DPI, selected))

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
    return failed, not_checked, reasons


def judge(cli, src, workdir):
    """Returns (required state, required reasons, mat2 state, mat2 reason)."""
    code, out, err = clean(cli, src, workdir)
    if code == 2:
        return "REFUSED", [err], "NOT CHECKED", "file refused"
    if code != 0 or out is None:
        return "FAIL", ["cleaner exit %d: %s" % (code, err)], "NOT CHECKED", "cleaner failed"

    failed, not_checked, reasons = compare(src, out, workdir)

    code2, out2, _ = clean(cli, out, workdir)
    if code2 != 0 or out2 is None:
        failed = True
        reasons.append("second clean of the output failed (exit %d)" % code2)
    else:
        with open(out, "rb") as a, open(out2, "rb") as b:
            if a.read() != b.read():
                failed = True
                reasons.append("second clean changed the output")

    m_ok, m_detail = mat2_clean(out)
    if m_ok is None:
        m_state, m_reason = "NOT CHECKED", m_detail
    elif m_ok:
        m_state, m_reason = "PASS", "no metadata"
    else:
        m_state, m_reason = "FAIL", "metadata: " + m_detail

    if failed:
        return "FAIL", reasons, m_state, m_reason
    if not_checked:
        return "NOT CHECKED", reasons, m_state, m_reason
    return "PASS", ["all required gates passed"] + reasons, m_state, m_reason


# ---- self-test -------------------------------------------------------------

def _jpeg_bytes(cmyk=False):
    import io
    im = Image.new("CMYK" if cmyk else "RGB", (16, 12), (200, 40, 30, 10) if cmyk else (200, 40, 30))
    buf = io.BytesIO()
    im.save(buf, "JPEG", quality=90)
    return buf.getvalue()


def _pdf(objects):
    """A classic-xref PDF from object bodies, numbered from 1."""
    out = bytearray(b"%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
    offsets = []
    for i, body in enumerate(objects, 1):
        offsets.append(len(out))
        out += b"%d 0 obj\n" % i + body + b"\nendobj\n"
    xref = len(out)
    out += b"xref\n0 %d\n0000000000 65535 f \n" % (len(objects) + 1)
    for off in offsets:
        out += b"%010d 00000 n \n" % off
    out += b"trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n" % (len(objects) + 1, xref)
    return bytes(out)


def _image_pdf(image_dict, image_data):
    content = b"q 200 0 0 200 0 0 cm /Im1 Do Q\n"
    return _pdf([
        b"<< /Type /Catalog /Pages 2 0 R >>",
        b"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
        b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject << /Im1 5 0 R >> >> >>",
        b"<< /Length %d >>\nstream\n" % len(content) + content + b"\nendstream",
        b"<< " + image_dict + b" /Length %d >>\nstream\n" % len(image_data) + image_data + b"\nendstream",
    ])


def selftest():
    """Feeds the render and text gates the outputs they must reject, and one they must accept."""
    import io
    results = []

    def case(name, want, got):
        ok = got == want
        print(("ok   " if ok else "BAD  ") + name + ": %s (want %s)" % (got, want))
        results.append(ok)

    if Image is None or not have("pdftoppm") or not have("pdftotext"):
        print("BAD  selftest needs Pillow, pdftoppm and pdftotext")
        return 1

    jpeg = _jpeg_bytes()
    base = b"/Type /XObject /Subtype /Image /Width 16 /Height 12 /ColorSpace /DeviceRGB /BitsPerComponent 8"
    good = _image_pdf(base + b" /Filter /DCTDecode", jpeg)
    # The exact defect: a JPEG written under FlateDecode, which viewers cannot decode.
    bad = _image_pdf(base + b" /Filter /FlateDecode", jpeg)
    # The same defect with the filter chain the cleaner accepts.
    bad_chain = _image_pdf(base + b" /Filter [/FlateDecode /DCTDecode]", jpeg)

    with tempfile.TemporaryDirectory(prefix="pdfgate-selftest-") as d:
        paths = {}
        for name, data in (("good", good), ("bad", bad), ("bad_chain", bad_chain)):
            p = os.path.join(d, name + ".pdf")
            with open(p, "wb") as f:
                f.write(data)
            paths[name] = p

        work = os.path.join(d, "w")
        os.makedirs(work)
        # The exact case: the broken output must fail the gates (renderer error and pixels).
        failed, nc, reasons = compare(paths["good"], paths["bad"], work)
        case("broken JPEG as FlateDecode fails", True, failed)
        print("     reasons: " + " | ".join(reasons)[:300])
        failed2, _, reasons2 = compare(paths["good"], paths["bad_chain"], work)
        case("broken JPEG in a [Flate DCT] chain fails", True, failed2)
        # A faithful copy must pass.
        failed3, nc3, reasons3 = compare(paths["good"], paths["good"], work)
        case("identical copy passes", False, failed3)
        # RGB-only difference on opaque pixels must fail (the alpha-only check did not).
        a = os.path.join(d, "a.png")
        b = os.path.join(d, "b.png")
        Image.new("RGBA", (16, 16), (200, 100, 50, 255)).save(a)
        Image.new("RGBA", (16, 16), (201, 100, 50, 255)).save(b)
        case("RGB-only difference detected", False, same_pixels([a], [b]))
        case("same RGBA image accepted", True, same_pixels([a], [a]))
        # Error text in the output only must fail.
        e_out = error_lines(b"Syntax Error (1285): Unknown compression method in flate stream\n")
        e_src = error_lines(b"")
        case("renderer error only in output detected", True, bool(e_out - e_src))

    passed = sum(results)
    print("selftest: %d of %d cases behaved as required" % (passed, len(results)))
    return 0 if passed == len(results) else 1


def main(argv):
    if len(argv) >= 2 and argv[1] == "--selftest":
        return selftest()
    if len(argv) < 3:
        print(__doc__)
        return 1
    corpus, cli = argv[1], argv[2]
    filt = argv[3] if len(argv) > 3 else ""
    files = sorted(p for p in glob.glob(os.path.join(corpus, "**", "*.pdf"), recursive=True) if filt in p)
    req = {"PASS": 0, "REFUSED": 0, "NOT CHECKED": 0, "FAIL": 0}
    mat = {"PASS": 0, "NOT CHECKED": 0, "FAIL": 0}
    for src in files:
        with tempfile.TemporaryDirectory() as work:
            state, reasons, m_state, m_reason = judge(cli, src, work)
        req[state] += 1
        mat[m_state] += 1
        print("%-12s mat2 %-12s %s  %s" % (state, m_state, os.path.relpath(src, corpus),
                                       "; ".join(reasons + ["mat2: " + m_reason])[:300]))
    print("total %d required: %s" % (len(files), ", ".join("%s %d" % (k, v) for k, v in req.items())))
    print("total %d mat2: %s" % (len(files), ", ".join("%s %d" % (k, v) for k, v in mat.items())))
    return 1 if req["FAIL"] else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
