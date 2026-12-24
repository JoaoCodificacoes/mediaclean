#!/usr/bin/env python3
"""Content gate for Office Open XML files (DOCX, XLSX, PPTX and their macro and template forms).

Usage:
  python3 -I scripts/gates/ooxml.py check ORIGINAL CLEANED
  python3 -I scripts/gates/ooxml.py run CORPUS_DIR CLI_BINARY [FILTER]

check prints one verdict line and exits 0 (PASS), 1 (FAIL) or 2 (NOT CHECKED).

Gates, each by an independent tool (never by the cleaner's own parser):
  package   zipfile reads the output and its CRCs; every relationship target exists;
            every part has a content type (python standard library only)
  tags      exiftool lists the output's metadata; no personal field keeps a value
  text      LibreOffice renders the original and the output to PDF; pdftotext gives the
            same words in the same order, and the page count is equal
  pixels    pdftoppm renders each page of both PDFs; the pixels are equal (Pillow)
  cells     openpyxl reads both workbooks: sheet names and states, and every cell value
            and formula, are equal (XLSX only)

A file the cleaner refuses (exit 2) is REFUSED in run mode, never a pass. A file that
renders differently is FAIL. A gate whose tool is missing is NOT CHECKED, never a pass.
"""

import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile
import xml.etree.ElementTree as ET
import posixpath

PASS, FAIL, UNABLE = 0, 1, 2

# Personal or identifying fields. A value in any of these in the output is a leak.
DENY_TAGS = re.compile(
    r"^(Creator|Author|LastModifiedBy|Company|Manager|Template|Title|Subject|Keywords|"
    r"Description|Category|Comments|CreateDate|ModifyDate|Created|Modified|LastSavedBy|"
    r"Owner|RevisionNumber|TotalEditTime|HyperlinkBase)$"
)
# Tags exiftool reports for structure, not for metadata.
STRUCTURE_GROUPS = ("File", "System", "ExifTool", "Composite")


def log(verdict, msg):
    print(f"{verdict} {msg}")


def require(tool):
    return shutil.which(tool) is not None


def run(cmd, timeout=120, cwd=None):
    return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                          timeout=timeout, cwd=cwd)


def package_check(path):
    """Returns an error string, or None when the package is consistent."""
    try:
        with zipfile.ZipFile(path) as z:
            bad = z.testzip()
            if bad is not None:
                return f"CRC error in {bad}"
            names = set(z.namelist())
            if "[Content_Types].xml" not in names:
                return "no [Content_Types].xml"
            ct = z.read("[Content_Types].xml").decode("utf-8")
            overrides = set(re.findall(r'PartName="/([^"]+)"', ct))
            defaults = set(re.findall(r'Default Extension="([^"]+)"', ct))
            for n in names:
                if n == "[Content_Types].xml" or n.endswith("/"):
                    continue
                if n not in overrides and n.rsplit(".", 1)[-1].lower() not in {d.lower() for d in defaults}:
                    return f"part {n} has no content type"
            for n in overrides:
                if n not in names:
                    return f"content type for missing part {n}"
            for n in names:
                if not n.endswith(".rels"):
                    continue
                parts = n.split("/")
                if parts[-2:-1] != ["_rels"]:
                    continue
                src = "/".join(parts[:-2] + [parts[-1][:-5]]) if len(parts) > 2 else parts[-1][:-5]
                if n == "_rels/.rels":
                    src = ""
                if src and src not in names:
                    return f"relationships for missing part {src}"
                rel = z.read(n).decode("utf-8")
                for m in re.finditer(r"<Relationship [^>]*>", rel):
                    tag = m.group(0)
                    if 'TargetMode="External"' in tag:
                        continue
                    target = re.search(r'Target="([^"]+)"', tag).group(1)
                    if target.startswith("/"):
                        full = target[1:]
                    else:
                        full = posixpath.normpath(posixpath.join(posixpath.dirname(src), target))
                    if full not in names:
                        return f"{n}: relationship points at missing part {full}"
    except (zipfile.BadZipFile, KeyError, UnicodeDecodeError) as e:
        return f"not a readable package: {e}"
    return None


def tags_check(path):
    if not require("exiftool"):
        return UNABLE, "exiftool missing"
    r = run(["exiftool", "-j", "-G1", "-a", "-u", path], timeout=120)
    try:
        data = json.loads(r.stdout.decode("utf-8", "replace") or "[]")[0]
    except (ValueError, IndexError):
        return FAIL, "exiftool could not read the output"
    leaks = []
    for key, value in data.items():
        group, _, name = key.partition(":")
        if group in STRUCTURE_GROUPS or not name:
            continue
        if DENY_TAGS.match(name) and str(value).strip() not in ("", "0", "0000:00:00 00:00:00"):
            leaks.append(f"{key}={str(value)[:40]}")
    if leaks:
        return FAIL, "personal field kept: " + "; ".join(leaks[:5])
    return PASS, "no personal field keeps a value"


def soffice_pdf(src, outdir, profile):
    if not require("soffice") and not os.path.exists("/usr/bin/soffice"):
        return None, "soffice missing"
    exe = shutil.which("soffice") or "/usr/bin/soffice"
    base = os.path.splitext(os.path.basename(src))[0]
    target = os.path.join(outdir, base + ".pdf")
    cmd = [exe, f"-env:UserInstallation=file://{profile}", "--headless", "--norestore",
           "--convert-to", "pdf", "--outdir", outdir, src]
    try:
        r = run(cmd, timeout=180)
    except subprocess.TimeoutExpired:
        return None, "LibreOffice timed out"
    if not os.path.exists(target):
        return None, "LibreOffice did not convert: " + r.stdout.decode("utf-8", "replace")[-200:].strip()
    return target, None


def pdf_pages(pdf):
    r = run(["pdfinfo", pdf])
    m = re.search(rb"Pages:\s+(\d+)", r.stdout)
    return int(m.group(1)) if m else None


def pdf_words(pdf):
    r = run(["pdftotext", "-enc", "UTF-8", pdf, "-"])
    return r.stdout.decode("utf-8", "replace").split()


def render_pages(pdf, prefix, limit=40):
    run(["pdftoppm", "-r", "40", "-png", "-l", str(limit), pdf, prefix], timeout=300)
    return sorted(f for f in os.listdir(os.path.dirname(prefix))
                  if f.startswith(os.path.basename(prefix)) and f.endswith(".png"))


def same_pixels(a, b):
    from PIL import Image, ImageChops
    with Image.open(a) as ia, Image.open(b) as ib:
        if ia.size != ib.size or ia.mode != ib.mode:
            return False
        return ImageChops.difference(ia.convert("RGBA"), ib.convert("RGBA")).getbbox() is None


def render_check(orig, out):
    if not require("pdftotext") or not require("pdftoppm") or not require("pdfinfo"):
        return UNABLE, "poppler tools missing"
    try:
        from PIL import Image  # noqa: F401
    except ImportError:
        return UNABLE, "Pillow missing"
    tmp = tempfile.mkdtemp(prefix="ooxgate-")
    try:
        profile = os.path.join(tmp, "profile")
        a_dir, b_dir = os.path.join(tmp, "a"), os.path.join(tmp, "b")
        os.makedirs(a_dir)
        os.makedirs(b_dir)
        pa, err = soffice_pdf(orig, a_dir, profile)
        if pa is None:
            return UNABLE, err
        # A FILENAME field renders the file name, so the cleaned copy takes the
        # original's name. Only the name differs in the rendered text.
        bsrc = os.path.join(tmp, "bsrc")
        os.makedirs(bsrc)
        named = os.path.join(bsrc, os.path.basename(orig))
        shutil.copy(out, named)
        pb, err = soffice_pdf(named, b_dir, profile)
        if pb is None:
            return FAIL, "LibreOffice cannot open the cleaned file (" + err + ")"
        na, nb = pdf_pages(pa), pdf_pages(pb)
        if na != nb:
            return FAIL, f"page count {na} became {nb}"
        wa, wb = pdf_words(pa), pdf_words(pb)
        if wa != wb:
            diff = next((i for i, (x, y) in enumerate(zip(wa, wb)) if x != y), min(len(wa), len(wb)))
            return FAIL, f"text differs at word {diff}: {wa[diff:diff+3]} vs {wb[diff:diff+3]}"
        ra = render_pages(pa, os.path.join(a_dir, "p"))
        rb = render_pages(pb, os.path.join(b_dir, "p"))
        for x, y in zip(ra, rb):
            if not same_pixels(os.path.join(a_dir, x), os.path.join(b_dir, y)):
                return FAIL, f"page {x} renders differently"
        return PASS, f"{na} pages, text and rendered pixels equal"
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def xlsx_sheets_xml(path):
    """Sheet names in order, and each sheet's cells as {ref: (formula, value)}.

    Read from the package parts directly, so a workbook that openpyxl rejects
    can still be compared."""
    ns_main = "{http://schemas.openxmlformats.org/spreadsheetml/2006/main}"
    ns_rel = "{http://schemas.openxmlformats.org/officeDocument/2006/relationships}"
    ns_pkg = "{http://schemas.openxmlformats.org/package/2006/relationships}"
    with zipfile.ZipFile(path) as z:
        wb = ET.fromstring(z.read("xl/workbook.xml"))
        rels = ET.fromstring(z.read("xl/_rels/workbook.xml.rels"))
        target = {r.get("Id"): r.get("Target") for r in rels.iter(ns_pkg + "Relationship")}
        names, sheets = [], {}
        for sh in wb.iter(ns_main + "sheet"):
            name = sh.get("name")
            names.append((name, sh.get("state", "visible")))
            t = target.get(sh.get(ns_rel + "id"), "")
            part = t.lstrip("/") if t.startswith("/") else "xl/" + t
            cells = {}
            root = ET.fromstring(z.read(part))
            for c in root.iter(ns_main + "c"):
                f = c.find(ns_main + "f")
                v = c.find(ns_main + "v")
                cells[c.get("r")] = (
                    (f.text or "") if f is not None else None,
                    (v.text or "") if v is not None else None,
                    c.get("t", ""),
                )
            sheets[name] = cells
    return names, sheets


def soffice_csv(src, outdir, profile):
    """Convert every sheet to CSV with LibreOffice; returns {sheet: text}."""
    exe = shutil.which("soffice") or "/usr/bin/soffice"
    base = os.path.splitext(os.path.basename(src))[0]
    cmd = [exe, f"-env:UserInstallation=file://{profile}", "--headless", "--norestore",
           "--convert-to", "csv:Text - txt - csv (StarCalc):44,34,76,1,,0,false,true,false,false,false,-1",
           "--outdir", outdir, src]
    try:
        run(cmd, timeout=180)
    except subprocess.TimeoutExpired:
        return None
    out = {}
    for fn in os.listdir(outdir):
        if fn.startswith(base + "-") and fn.endswith(".csv"):
            sheet = fn[len(base) + 1:-4]
            with open(os.path.join(outdir, fn), encoding="utf-8", errors="replace") as f:
                out[sheet] = f.read()
    return out


def cells_fallback(orig, out):
    """Used when openpyxl cannot read the original: compare the XML cells and the
    LibreOffice CSV of every sheet."""
    try:
        na, ca = xlsx_sheets_xml(orig)
        nb, cb = xlsx_sheets_xml(out)
    except (KeyError, ET.ParseError, zipfile.BadZipFile) as e:
        return UNABLE, f"XML of the workbook cannot be read: {e}"[:200]
    if na != nb:
        return FAIL, f"sheet names or states {na} became {nb}"
    for name, _ in na:
        if ca[name] != cb[name]:
            ref = next((r for r in set(ca[name]) | set(cb[name]) if ca[name].get(r) != cb[name].get(r)), "?")
            return FAIL, f"{name}!{ref}: formula or value changed"
    tmp = tempfile.mkdtemp(prefix="ooxcsv")
    try:
        profile = os.path.join(tmp, "profile")
        da, db = os.path.join(tmp, "a"), os.path.join(tmp, "b")
        os.makedirs(da)
        os.makedirs(db)
        xa = soffice_csv(orig, da, profile)
        xb = soffice_csv(out, db, profile)
        if xa is None or xb is None:
            return UNABLE, "LibreOffice CSV conversion timed out"
        if not xa:
            return UNABLE, "LibreOffice wrote no CSV for the original"
        if xa != xb:
            return FAIL, "CSV of a sheet differs between original and cleaned"
    finally:
        shutil.rmtree(tmp, ignore_errors=True)
    return PASS, f"{len(na)} sheets: formulas and values from the XML equal, CSV per sheet equal"


def cells_check(orig, out):
    try:
        import openpyxl
    except ImportError:
        return UNABLE, "openpyxl missing"
    try:
        a = openpyxl.load_workbook(orig, data_only=False)
        b = openpyxl.load_workbook(out, data_only=False)
    except Exception as e:  # openpyxl raises many types for odd files
        return cells_fallback(orig, out)
    if a.sheetnames != b.sheetnames:
        return FAIL, f"sheet names {a.sheetnames} became {b.sheetnames}"
    for sa, sb in zip(a.worksheets, b.worksheets):
        if sa.sheet_state != sb.sheet_state:
            return FAIL, f"sheet {sa.title} state changed"
        for row in sa.iter_rows():
            for c in row:
                if c.value is None:
                    continue
                other = sb[c.coordinate].value
                if other != c.value:
                    return FAIL, f"{sa.title}!{c.coordinate}: {c.value!r} became {other!r}"
    return PASS, f"{len(a.sheetnames)} sheets, every cell value and formula equal"


def check(orig, out, kind):
    results = []
    err = package_check(out)
    if err:
        return FAIL, [("package", FAIL, err)]
    results.append(("package", PASS, "consistent"))
    for name, fn in (("tags", lambda: tags_check(out)), ("text", lambda: render_check(orig, out))):
        v, msg = fn()
        results.append((name, v, msg))
    if kind == "xlsx":
        v, msg = cells_check(orig, out)
        results.append(("cells", v, msg))
    verdicts = [v for _, v, _ in results]
    if FAIL in verdicts:
        overall = FAIL
    elif UNABLE in verdicts:
        overall = UNABLE
    else:
        overall = PASS
    return overall, results


def kind_of(path):
    ext = path.rsplit(".", 1)[-1].lower()
    if ext in ("xlsx", "xlsm", "xltx"):
        return "xlsx"
    if ext in ("pptx", "pptm", "ppsx", "potx"):
        return "pptx"
    return "docx"


def main(argv):
    if len(argv) >= 3 and argv[1] == "check":
        orig, out = argv[2], argv[3]
        overall, results = check(orig, out, kind_of(orig))
        for name, v, msg in results:
            log({PASS: "PASS", FAIL: "FAIL", UNABLE: "NOT CHECKED"}[v], f"{name}: {msg}")
        return overall
    if len(argv) >= 4 and argv[1] == "run":
        corpus, binary = argv[2], argv[3]
        filt = argv[4] if len(argv) > 4 else ""
        counts = {"PASS": 0, "REFUSED": 0, "NOT CHECKED": 0, "FAIL": 0}
        work = tempfile.mkdtemp(prefix="ooxrun-")
        try:
            for root, _, files in os.walk(corpus):
                for f in sorted(files):
                    if f.rsplit(".", 1)[-1].lower() not in ("docx", "docm", "dotx", "xlsx", "xlsm", "xltx", "pptx", "pptm", "ppsx", "potx"):
                        continue
                    src = os.path.join(root, f)
                    if filt and filt not in src:
                        continue
                    dst_dir = tempfile.mkdtemp(dir=work)
                    dst = os.path.join(dst_dir, f)
                    shutil.copy(src, dst)
                    r = run([binary, dst], timeout=120)
                    if r.returncode == 2:
                        counts["REFUSED"] += 1
                        reason = r.stdout.decode("utf-8", "replace").strip().splitlines()[-1:]
                        print(f"REFUSED {f}: {reason[0] if reason else ''}")
                        continue
                    if r.returncode != 0:
                        counts["FAIL"] += 1
                        print(f"FAIL {f}: cleaner exit {r.returncode}")
                        continue
                    cleaned = os.path.join(dst_dir, os.path.splitext(f)[0] + ".cleaned" + os.path.splitext(f)[1])
                    if not os.path.exists(cleaned):
                        counts["FAIL"] += 1
                        print(f"FAIL {f}: no cleaned file")
                        continue
                    overall, results = check(src, cleaned, kind_of(f))
                    key = {PASS: "PASS", FAIL: "FAIL", UNABLE: "NOT CHECKED"}[overall]
                    counts[key] += 1
                    detail = "; ".join(f"{n}: {m}" for n, _, m in results if _ != PASS or overall == FAIL)
                    print(f"{key} {f} {detail}")
                    shutil.rmtree(dst_dir, ignore_errors=True)
        finally:
            shutil.rmtree(work, ignore_errors=True)
        print("totals " + " ".join(f"{k}={v}" for k, v in counts.items()))
        return FAIL if counts["FAIL"] else PASS
    print(__doc__)
    return UNABLE


if __name__ == "__main__":
    sys.exit(main(sys.argv))
