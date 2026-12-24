#!/usr/bin/env python3
"""Check that the scripts of an EPUB still parse after cleaning.

Usage: epub_scripts.py ORIGINAL.epub CLEANED.epub

Every script is extracted from both files: JavaScript members, and the text of
script elements in XHTML and SVG content documents. Each is checked with
`node --check`. A script that parsed in the original and does not parse in the
cleaned file is a FAIL. Exit 0 PASS, 1 FAIL, 3 NOT CHECKED (node missing).

Run with -I: the archive is untrusted data and is only read, never executed.
"""
import os
import shutil
import subprocess
import sys
import tempfile
import zipfile
import xml.etree.ElementTree as ET

JS_TYPES = {"text/javascript", "application/javascript", "application/ecmascript"}
XHTML_NS = "{http://www.w3.org/1999/xhtml}"
SVG_NS = "{http://www.w3.org/2000/svg}"


def scripts(path):
    """Return {label: source} for every script in the archive."""
    out = {}
    with zipfile.ZipFile(path) as z:
        names = z.namelist()
        opf = None
        for n in names:
            if n.lower().endswith(".opf"):
                opf = n
                break
        types = {}
        if opf:
            root = ET.fromstring(z.read(opf))
            base = os.path.dirname(opf)
            for item in root.iter():
                if item.tag.endswith("}item") or item.tag == "item":
                    href = item.get("href")
                    if href is None:
                        continue
                    full = os.path.normpath(os.path.join(base, href)).replace(os.sep, "/")
                    types[full] = item.get("media-type", "")
        for n in names:
            if types.get(n) in JS_TYPES or n.lower().endswith(".js"):
                out[n] = z.read(n).decode("utf-8", "replace")
                continue
            if types.get(n) not in ("application/xhtml+xml", "image/svg+xml"):
                continue
            try:
                root = ET.fromstring(z.read(n))
            except ET.ParseError:
                continue
            k = 0
            for e in root.iter():
                if e.tag in (XHTML_NS + "script", SVG_NS + "script", "script"):
                    text = "".join(e.itertext())
                    out[f"{n}#script{k}"] = text
                    k += 1
    return out


def parses(node, source):
    """True when node --check accepts the source."""
    fd, p = tempfile.mkstemp(suffix=".js", dir=WORK)
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        f.write(source)
    r = subprocess.run([node, "--check", p], stdout=subprocess.DEVNULL,
                       stderr=subprocess.DEVNULL, timeout=30)
    os.unlink(p)
    return r.returncode == 0


WORK = None


def main(argv):
    global WORK
    if len(argv) != 3:
        print(__doc__)
        return 2
    node = shutil.which("node")
    if node is None:
        print("NOT CHECKED: node is not installed")
        return 3
    WORK = tempfile.mkdtemp(prefix="epubjs-")
    try:
        before = scripts(argv[1])
        after = scripts(argv[2])
        broken = []
        for label, src in before.items():
            if not parses(node, src):
                continue
            if label not in after:
                if label.endswith(".js"):
                    broken.append(f"{label}: member removed")
                continue
            if not parses(node, after[label]):
                broken.append(f"{label}: no longer parses")
        if broken:
            for b in broken:
                print("FAIL", b)
            return 1
        print(f"PASS {len(before)} scripts checked, {sum(1 for s in before.values() if not parses(node, s))} did not parse before either")
        return 0
    finally:
        shutil.rmtree(WORK, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
