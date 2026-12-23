#!/usr/bin/env python3
"""XML gate: Python's standard parser (xml.etree, expat) checks the cleaned file.

For each XML file the gate builds the expected document from the source alone:
comments and processing instructions are dropped, every element and attribute in a
metadata vocabulary is dropped with its content, and namespace declarations of
those vocabularies are not kept. The expected document is then compared with the
cleaned output, both in C14N form. The cleaned output must be well-formed.

    python3 -I scripts/gates/xml.py MEDIACLEAN_BINARY FILE...

Verdicts: PASS, REFUSED (typed refusal, with the reason), NOT CHECKED (the source
is not readable by expat), FAIL. Exit status 1 on any FAIL. --selftest checks the
gate fails bad outputs.

The metadata list below is written out here, from the vocabularies' own names, and
is not read from the cleaner.
"""
import io
import json
import os
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET

# Namespace URIs whose elements and attributes are metadata. Written independently
# of the cleaner's list.
METADATA_NS = {
    "http://www.w3.org/1999/02/22-rdf-syntax-ns#",
    "http://purl.org/dc/elements/1.1/",
    "http://purl.org/dc/terms/",
    "http://creativecommons.org/ns#",
    "adobe:ns:meta/",
    "http://ns.adobe.com/xap/1.0/",
    "http://ns.adobe.com/xap/1.0/mm/",
    "http://ns.adobe.com/xap/1.0/rights/",
    "http://ns.adobe.com/exif/1.0/",
    "http://ns.adobe.com/tiff/1.0/",
    "http://ns.adobe.com/photoshop/1.0/",
    "http://iptc.org/std/Iptc4xmpCore/1.0/xmlns/",
    "http://www.inkscape.org/namespaces/inkscape",
    "http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd",
    "http://ns.adobe.com/AdobeIllustrator/10.0/",
    "http://ns.adobe.com/Graphs/1.0/",
}


def parse_tree(data):
    """Parses with comments and processing instructions ignored; tails are kept."""
    builder = ET.TreeBuilder(insert_comments=False, insert_pis=False)
    parser = ET.XMLParser(target=builder)
    parser.feed(data)
    return builder.close()


def ns_of(tag):
    if tag.startswith("{"):
        return tag[1:].split("}", 1)[0]
    return ""


def expected_tree(root):
    """Removes metadata elements (keeping their tails) and metadata attributes."""

    def prune(parent):
        for child in list(parent):
            if ns_of(child.tag) in METADATA_NS:
                # Keep the text after the removed element, as the cleaner does.
                tail = child.tail or ""
                idx = list(parent).index(child)
                if idx == 0:
                    parent.text = (parent.text or "") + tail
                else:
                    prev = list(parent)[idx - 1]
                    prev.tail = (prev.tail or "") + tail
                parent.remove(child)
                continue
            for name in list(child.attrib):
                if ns_of(name) in METADATA_NS:
                    del child.attrib[name]
            prune(child)

    for name in list(root.attrib):
        if ns_of(name) in METADATA_NS:
            del root.attrib[name]
    prune(root)
    return root


def canon(root):
    if root is None:
        raise ET.ParseError("no root element")
    buf = io.StringIO()
    ET.ElementTree(root).write(buf, encoding="unicode")
    return ET.canonicalize(buf.getvalue(), strip_text=False)


def check(src_bytes, out_bytes):
    """Returns a list of problems; empty when the output is as expected."""
    try:
        src = parse_tree(src_bytes)
    except ET.ParseError as e:
        return ["NOT CHECKED: source is not readable by expat (%s)" % e]
    try:
        out = parse_tree(out_bytes)
        got = canon(out)
    except ET.ParseError as e:
        return ["output is not well-formed: %s" % e]
    want = canon(expected_tree(src))
    if want != got:
        return ["cleaned XML differs from the expected tree (%d vs %d bytes of C14N)" % (len(got), len(want))]
    return []


def judge(cli, src):
    proc = subprocess.run([cli, "--json", src], capture_output=True, timeout=300)
    if proc.returncode == 2:
        return "REFUSED", proc.stderr.decode("utf-8", "replace").strip()[-160:]
    if proc.returncode != 0:
        return "FAIL", "cleaner exit %d: %s" % (proc.returncode, proc.stderr.decode("utf-8", "replace")[-160:])
    stem, ext = os.path.splitext(src)
    cleaned = stem + ".cleaned" + ext
    with open(src, "rb") as f:
        orig = f.read()
    with open(cleaned, "rb") as f:
        out = f.read()
    problems = check(orig, out)
    if problems and problems[0].startswith("NOT CHECKED"):
        return "NOT CHECKED", problems[0][len("NOT CHECKED: "):]
    if problems:
        return "FAIL", "; ".join(problems[:3])
    return "PASS", "well-formed; equals the expected tree (metadata removed, rest identical)"


def selftest():
    src = (b'<?xml version="1.0"?><!-- c --><r xmlns:dc="http://purl.org/dc/elements/1.1/">'
           b'<dc:creator>x</dc:creator><v xmlns="urn:v">keep</v></r>')
    good = b'<?xml version="1.0"?><r xmlns="urn:v"><v>keep</v></r>'
    # The `good` output has no namespace prefix; C14N compares URIs, so v is in urn:v.
    good = b'<?xml version="1.0"?><r><v xmlns="urn:v">keep</v></r>'
    checks = [
        ("clean output passes", check(src, good) == []),
        ("metadata left in is caught", check(src, src) != []),
        ("changed text is caught", check(src, good.replace(b"keep", b"kept")) != []),
        ("broken output is caught", check(src, b"<r><v></r>") != []),
    ]
    bad = [n for n, ok in checks if not ok]
    for n in bad:
        print("FAIL selftest: %s" % n)
    if not bad:
        print("PASS selftest: xml gate passes a clean file and catches %d bad outputs" % (len(checks) - 1))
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
