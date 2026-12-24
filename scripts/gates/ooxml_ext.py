#!/usr/bin/env python3
"""Build clean/ooxml_ext.txt: names and decisions for OOXML extension markup.

Usage: python3 -I scripts/gates/ooxml_ext.py OUT TOKENS DIR [DIR...]

Reads the real packages under DIR (zip parts only, names only, no values) and
writes two kinds of line, tab separated:

  N<TAB>namespace<TAB>name name ...       element names seen in an extension namespace
  U<TAB>extension uri<TAB>keep|drop<TAB>reason  decision for one <ext uri=...>

An extension namespace is a namespace that is not one of the core OOXML
namespaces, not mc, and not an XML Schema or NIAM namespace. An extension
element whose name is not in its namespace's N line is dropped by the cleaner.
Fingerprint identifiers are dropped by decision (U lines with drop, and names
left out of N lines).
"""

import collections
import os
import sys
import zipfile
import zlib
import xml.etree.ElementTree as ET

CORE = ("http://schemas.openxmlformats.org/", "http://schemas.microsoft.com/office/mac/")
SKIP = ("http://www.w3.org/", "http://niem.gov/", "urn:")
MC = "http://schemas.openxmlformats.org/markup-compatibility/2006"

# Decisions by a person, with the reason. Anything not here is kept.
DROP = {
    "{BB962C8B-B14F-4D97-AF65-F5344CB8AC3E}": "p14:creationId, a random id that fingerprints the file",
    "{FF2B5EF4-FFF2-40B4-BE49-F238E27FC236}": "a16:creationId, a random id that fingerprints the file",
    "{D42A27DB-BD31-4B8C-83A1-F6EECF244321}": "p14 modId, a modification id; not needed to render",
    "http://schemas.microsoft.com/office/mac/excel/2008/main": "Mac platform markers (ArchID, PLV); not needed to render",
}
# Entries written by hand, not seen in the corpus. They are from the
# Microsoft extension documentation as recalled ([MS-PPTX] sections; the SVG
# blip of the 2016 drawing extension); they were not checked against the
# published pages in this run. Each name is kept so the sections and the
# SVG blip are not dropped.
KNOWN_NAMES = {
    "http://schemas.microsoft.com/office/powerpoint/2010/main": ["sectionLst", "section", "sldIdLst", "sldId"],
    "http://schemas.microsoft.com/office/drawing/2016/SVG/main": ["svgBlip"],
}
KNOWN_KEEP = {
    "{521415D9-36F7-43E2-AB2F-B90AF26B5E84}": "PowerPoint sections (p14:sectionLst)",
    "{96DAC541-7B7A-43D3-8B79-37D633B846F1}": "SVG picture (asvg:svgBlip)",
}
DROP_NAMES = {"docId", "creationId", "modId", "ArchID", "PLV"}  # never listed in an N line


def loc(t):
    return t.split("}", 1)[1] if t.startswith("{") else t


def ns(t):
    return t[1:].split("}", 1)[0] if t.startswith("{") else ""


def main(out, tokens_path, dirs):
    tokens = set(open(tokens_path, encoding="ascii").read().split("\n"))
    names = collections.defaultdict(set)
    uris = {}
    for top in dirs:
        for dp, _, fs in os.walk(top):
            for f in fs:
                if not f.lower().endswith((".docx", ".xlsx", ".pptx", ".docm", ".xlsm", ".pptm", ".potx", ".xltx", ".dotx")):
                    continue
                try:
                    z = zipfile.ZipFile(os.path.join(dp, f))
                except (zipfile.BadZipFile, OSError):
                    continue
                for n in z.namelist():
                    if not n.endswith(".xml"):
                        continue
                    try:
                        root = ET.fromstring(z.read(n))
                    except (ET.ParseError, zipfile.BadZipFile, zlib.error, OSError, KeyError):
                        continue
                    for e in root.iter():
                        space, l = ns(e.tag), loc(e.tag)
                        if l == "ext" and "uri" in e.attrib:
                            uris[e.attrib["uri"]] = True
                        if space.startswith(("http://", "https://", "urn:")) and not space.startswith(CORE + SKIP) and space != MC and l not in tokens:
                            names[space].add(l)
    for space, extra in KNOWN_NAMES.items():
        names[space].update(extra)
    lines = []
    for space in sorted(names):
        keep = sorted(n for n in names[space] if n not in DROP_NAMES)
        if keep:
            lines.append("N\t%s\t%s" % (space, " ".join(keep)))
    for u in KNOWN_KEEP:
        uris[u] = True
    for u in sorted(uris):
        if u in DROP:
            lines.append("U\t%s\tdrop\t%s" % (u, DROP[u]))
        elif u in KNOWN_KEEP:
            lines.append("U\t%s\tkeep\t%s" % (u, KNOWN_KEEP[u]))
        elif not u.startswith("http"):
            lines.append("U\t%s\tkeep\t" % u)
    with open(out, "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")
    print(len(lines), "lines")


if __name__ == "__main__":
    if len(sys.argv) < 4:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2], sys.argv[3:])
