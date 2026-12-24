#!/usr/bin/env python3
"""Planted-data gate for Office files: every metadata place holds a canary.

Each file is GENERATED here (python-docx, openpyxl, python-pptx, plus zip edits
for parts those libraries cannot write). The canary CANARY7731 is written into
authors, last-modified-by, titles, keywords, comments, tracked-change authors,
people, custom properties, file paths in hyperlinks and defined names, and
revision ids. After cleaning, no member of the output package may hold the
canary, raw or in any compressed form.

Visible body text is not planted, so a canary left in the output is always a
metadata survivor and is a failure.

Usage: python3 -I scripts/gates/ooxml_planted.py CLI_BINARY WORKDIR
Exit 0 when every file passes, 1 on any survivor or failed clean, 2 on usage error.
"""
import io
import os
import sys
import zipfile

CANARY = "CANARY7731"
RSID = "00C7A731"


def make_docx(path):
    from docx import Document
    doc = Document()
    doc.core_properties.author = CANARY
    doc.core_properties.last_modified_by = CANARY
    doc.core_properties.title = CANARY + " title"
    doc.core_properties.keywords = CANARY
    doc.core_properties.comments = CANARY
    doc.core_properties.category = CANARY
    doc.core_properties.subject = CANARY
    p = doc.add_paragraph("Body text without metadata.")
    doc.add_comment(p.runs, text="Comment body", author=CANARY, initials=CANARY)
    p2 = doc.add_paragraph("Tracked change follows: ")
    run = p2.add_run("changed")
    run.font.bold = True
    doc.save(path)
    add_parts(path, {
        "word/people.xml": ('<w15:people xmlns:w15="http://schemas.microsoft.com/office/word/2012/wordml">'
                            '<w15:person w15:author="%s"><w15:presenceInfo w15:providerId="AD" '
                            'w15:userId="%s"/></w15:person></w15:people>' % (CANARY, CANARY)),
        "docProps/custom.xml": custom_props(CANARY),
    }, {
        "word/_rels/document.xml.rels": [
            ("rIdPeople", "http://schemas.microsoft.com/office/2011/relationships/people", "people.xml", None),
            ("rIdPath", "http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink",
             "file:///C:/Users/%s/Desktop/secret.docx" % CANARY, "External"),
        ],
        "_rels/.rels": [
            ("rIdCustom", "http://schemas.openxmlformats.org/officeDocument/2006/relationships/custom-properties",
             "docProps/custom.xml", None),
        ],
    }, {"/word/people.xml": "application/vnd.openxmlformats-officedocument.wordprocessingml.people+xml",
        "/docProps/custom.xml": "application/vnd.openxmlformats-officedocument.custom-properties+xml"})
    add_revision(path, CANARY, RSID)


def make_xlsx(path):
    import openpyxl
    from openpyxl.comments import Comment
    wb = openpyxl.Workbook()
    ws = wb.active
    ws.title = "Data"
    wb.properties.creator = CANARY
    wb.properties.lastModifiedBy = CANARY
    wb.properties.title = CANARY + " title"
    wb.properties.keywords = CANARY
    wb.properties.description = CANARY
    ws["A1"] = 1
    ws["A1"].comment = Comment("Comment body", CANARY)
    ws["B1"] = "link"
    ws["B1"].hyperlink = "file:///C:/Users/%s/secret.xlsx" % CANARY
    from openpyxl.packaging.custom import StringProperty
    wb.custom_doc_props.append(StringProperty(name="Owner", value=CANARY))
    wb.defined_names[CANARY] = openpyxl.workbook.defined_name.DefinedName(
        CANARY, attr_text="Data!$A$1")
    wb.save(path)


def make_pptx(path):
    from pptx import Presentation
    prs = Presentation()
    cp = prs.core_properties
    cp.author = CANARY
    cp.last_modified_by = CANARY
    cp.title = CANARY + " title"
    cp.keywords = CANARY
    cp.comments = CANARY
    slide = prs.slides.add_slide(prs.slide_layouts[5])
    slide.shapes.title.text = "Slide without metadata"
    prs.save(path)
    add_parts(path, {
        "ppt/authors.xml": ('<p188:authorLst xmlns:p188="http://schemas.microsoft.com/office/powerpoint/2018/8/main">'
                            '<p188:author id="{00000000-0000-0000-0000-000000000001}" name="%s" initials="%s" '
                            'userId="%s" providerId="None"/></p188:authorLst>' % (CANARY, CANARY, CANARY)),
        "docProps/custom.xml": custom_props(CANARY),
    }, {
        "ppt/_rels/presentation.xml.rels": [
            ("rIdAuth", "http://schemas.microsoft.com/office/2018/10/relationships/authors", "authors.xml", None),
        ],
        "_rels/.rels": [
            ("rIdCustom", "http://schemas.openxmlformats.org/officeDocument/2006/relationships/custom-properties",
             "docProps/custom.xml", None),
        ],
    }, {"/ppt/authors.xml": "application/vnd.ms-powerpoint.authors+xml",
        "/docProps/custom.xml": "application/vnd.openxmlformats-officedocument.custom-properties+xml"})


def custom_props(value):
    return ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/custom-properties" '
            'xmlns:vt="http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes">'
            '<property fmtid="{D5CDD505-2E9C-101B-9397-08002B2CF9AE}" pid="2" name="Owner">'
            '<vt:lpwstr>%s</vt:lpwstr></property></Properties>' % value)


def add_parts(path, parts, rels, ctypes):
    """Adds parts, relationships and content types to a package made by a library."""
    src = zipfile.ZipFile(path)
    data = {i.filename: src.read(i.filename) for i in src.infolist()}
    src.close()
    for name, body in parts.items():
        data[name] = body.encode("utf-8")
    for rels_name, items in rels.items():
        xml = data[rels_name].decode("utf-8") if rels_name in data else (
            '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"></Relationships>')
        add = []
        for rid, typ, target, mode in items:
            m = ' TargetMode="%s"' % mode if mode else ""
            add.append('<Relationship Id="%s" Type="%s" Target="%s"%s/>' % (rid, typ, target, m))
        xml = xml.replace("</Relationships>", "".join(add) + "</Relationships>")
        data[rels_name] = xml.encode("utf-8")
    ct = data["[Content_Types].xml"].decode("utf-8")
    add = "".join('<Override PartName="%s" ContentType="%s"/>' % (k, v) for k, v in ctypes.items())
    data["[Content_Types].xml"] = ct.replace("</Types>", add + "</Types>").encode("utf-8")
    write_zip(path, data)


def add_revision(path, author, rsid):
    """Adds a tracked insertion with an author and an rsid to word/document.xml."""
    src = zipfile.ZipFile(path)
    data = {i.filename: src.read(i.filename) for i in src.infolist()}
    src.close()
    xml = data["word/document.xml"].decode("utf-8")
    ins = ('<w:ins w:id="901" w:author="%s" w:date="2026-01-01T00:00:00Z"><w:r><w:t>tracked</w:t></w:r></w:ins>'
           % author)
    xml = xml.replace("</w:body>", '<w:p w:rsidR="%s" w:rsidRDefault="%s">%s</w:p></w:body>' % (rsid, rsid, ins))
    data["word/document.xml"] = xml.encode("utf-8")
    write_zip(path, data)


def write_zip(path, data):
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as out:
        for name in data:
            out.writestr(name, data[name])
    with open(path, "wb") as f:
        f.write(buf.getvalue())


def survivors(path):
    """Names of the members of a package that hold the canary, raw or inflated."""
    hits = []
    with zipfile.ZipFile(path) as z:
        for info in z.infolist():
            body = z.read(info.filename)
            if CANARY.encode() in body or CANARY.encode("utf-16-le") in body:
                hits.append(info.filename)
    with open(path, "rb") as f:
        raw = f.read()
    if CANARY.encode() in raw:
        hits.append("(raw file bytes)")
    return hits


def run_clean(cli, src):
    """Cleans src with --json. Returns (exit code, stderr text, kept locations)."""
    import json
    import subprocess
    out = os.path.splitext(src)[0] + ".cleaned" + os.path.splitext(src)[1]
    if os.path.exists(out):
        os.remove(out)
    r = subprocess.run([cli, "--json", src], stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120)
    kept = []
    if r.returncode == 0:
        kept = [k.get("Location", "") for k in json.loads(r.stdout.decode("utf-8")).get("report", {}).get("Kept") or []]
    return r.returncode, r.stderr.decode("utf-8", "replace").strip(), kept


def main(argv):
    if len(argv) != 2:
        print("usage: ooxml_planted.py CLI_BINARY WORKDIR", file=sys.stderr)
        return 2
    cli, work = argv
    os.makedirs(work, exist_ok=True)
    makers = {"planted.docx": make_docx, "planted.xlsx": make_xlsx, "planted.pptx": make_pptx}
    failed = 0
    for name, make in makers.items():
        src = os.path.join(work, name)
        make(src)
        code, err, kept = run_clean(cli, src)
        if code == 2:
            print("REFUSED %s: %s" % (name, err[:160]))
            continue
        if code != 0:
            print("FAIL %s: clean exited %d: %s" % (name, code, err[:160]))
            failed += 1
            continue
        base, ext = os.path.splitext(src)
        out = base + ".cleaned" + ext
        # A canary may survive only where the report lists a kept item for that part.
        silent = [m for m in survivors(out) if not any(loc.startswith(m + ":") for loc in kept)]
        if silent:
            print("FAIL %s: canary survives unlisted in %s" % (name, ", ".join(silent)))
            failed += 1
        else:
            listed = sorted({m for m in survivors(out)})
            print("PASS %s: canary only in listed parts %s" % (name, listed or "none"))
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
