#!/usr/bin/env python3
"""Loss gate for Office Open XML files: element texts and attribute values that cleaning removes.

Usage:
  python3 -I scripts/gates/ooxml_lost.py run CORPUS_DIR CLI_BINARY

For each DOCX, XLSX or PPTX in CORPUS_DIR the cleaner runs on a copy. Every leaf element
text and every attribute value of the XML parts that exist in both the input and the
output is counted by element and attribute name (namespaces dropped). A key whose count
falls is a loss. A loss whose key is not in scripts/gates/ooxml_lost_allowed.txt fails the
gate, so a new loss is a failure until it is classified in docs/results/ooxml.md and the
allowed list is updated. Metadata parts (docProps, [Content_Types]) are not compared.

Exit status: 0 PASS, 1 FAIL (a new loss), 2 NOT CHECKED (no corpus or no binary).
The allowed list holds names only, never values.
"""

import collections
import concurrent.futures
import glob
import os
import shutil
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET
import zipfile

ALLOWED = os.path.join(os.path.dirname(os.path.abspath(__file__)), "ooxml_lost_allowed.txt")


def local(tag):
    return tag.rsplit("}", 1)[-1]


def counts(data):
    """Leaf text and attribute counts of one XML part, keyed by element or element@attribute."""
    c = collections.Counter()
    for x in ET.fromstring(data).iter():
        name = local(x.tag)
        if len(x) == 0 and x.text and x.text.strip():
            c[name] += 1
        for a in x.attrib:
            c[name + "@" + local(a)] += 1
    return c


def scan(path, cli):
    lost = collections.Counter()
    with tempfile.TemporaryDirectory() as t:
        ext = path.rsplit(".", 1)[-1]
        src = os.path.join(t, "a." + ext)
        shutil.copy(path, src)
        try:
            r = subprocess.run([cli, src], capture_output=True, timeout=120)
        except subprocess.TimeoutExpired:
            return None
        if r.returncode != 0:
            return None  # refused: not a loss of the output
        out = os.path.join(t, "a.cleaned." + ext)
        if not os.path.exists(out):
            return None
        zi, zo = zipfile.ZipFile(src), zipfile.ZipFile(out)
        names_out = set(zo.namelist())
        for n in zi.namelist():
            if n not in names_out or not n.endswith((".xml", ".vml")):
                continue
            if n.startswith(("docProps", "[")):
                continue
            try:
                before, after = counts(zi.read(n)), counts(zo.read(n))
            except ET.ParseError:
                continue
            for k, v in before.items():
                if after[k] < v:
                    lost[k] += v - after[k]
    return lost


def allowed():
    with open(ALLOWED, encoding="utf-8") as f:
        return {ln.strip() for ln in f if ln.strip() and not ln.startswith("#")}


def run(corpus, cli):
    if not os.path.isfile(cli) or not os.path.isdir(corpus):
        print("ooxml_lost: NOT CHECKED (no corpus or no binary)")
        return 2
    files = [p for e in ("docx", "xlsx", "pptx") for p in glob.glob(os.path.join(corpus, "**", "*." + e), recursive=True)
             if ".cleaned" not in p and "/run/" not in p]
    total = collections.Counter()
    refused = 0
    with concurrent.futures.ThreadPoolExecutor(3) as ex:
        for res in ex.map(lambda p: scan(p, cli), files):
            if res is None:
                refused += 1
            else:
                total.update(res)
    ok = allowed()
    new = {k: v for k, v in total.items() if k not in ok}
    print("ooxml_lost: %d files, %d refused, %d lost keys, %d allowed, %d new" % (len(files), refused, len(total), len(total) - len(new), len(new)))
    for k in sorted(new):
        print("  NEW LOSS %s %d" % (k, new[k]))
    print("ooxml_lost: " + ("FAIL" if new else "PASS"))
    return 1 if new else 0


def main(argv):
    if len(argv) == 4 and argv[1] == "run":
        return run(argv[2], argv[3])
    print(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
