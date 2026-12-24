#!/usr/bin/env python3
"""Learns element and attribute local names from real OOXML files, in every
namespace, and writes two sorted name lists. Names are facts; no values are kept.

  python3 -I scripts/gates/ooxml_observed.py learn LIST OUTDIR
      Writes OUTDIR/ooxml_observed_elems.txt and OUTDIR/ooxml_observed_attrs.txt.
      A name is written when it occurs in at least one real file (the list is
      checked against LibreOffice, so a real name seen once is still a real name).

  python3 -I scripts/gates/ooxml_observed.py coverage LIST TOKENS
      Reports, for names in LIST, how many are in TOKENS (the LibreOffice list)
      and which are only in the corpus.

Reads untrusted files with the standard library only, run with -I.
"""
import collections
import io
import os
import sys
import xml.etree.ElementTree as ET
import zipfile

MIN_FILES = 1


def local(tag):
    return tag.split("}", 1)[1] if tag.startswith("{") else tag


EMBEDDED = (".xlsx", ".docx", ".pptx", ".xlsm", ".docm", ".pptm")


def file_names(path, elems, attrs, depth=0):
    try:
        z = zipfile.ZipFile(path)
    except (zipfile.BadZipFile, OSError):
        return
    e_seen, a_seen = set(), set()
    for n in z.namelist():
        if n.lower().endswith(EMBEDDED) and depth < 2:
            # Embedded Office packages are read too: the cleaner checks them.
            try:
                inner = io.BytesIO(z.read(n))
            except (KeyError, zipfile.BadZipFile):
                continue
            nested = collections.Counter(), collections.Counter()
            file_names_from(inner, nested[0], nested[1], depth + 1)
            for x in nested[0]:
                e_seen.add(x)
            for x in nested[1]:
                a_seen.add(x)
            continue
        if not n.lower().endswith((".xml", ".rels", ".vml")):
            continue
        try:
            root = ET.fromstring(z.read(n))
        except (ET.ParseError, KeyError, ValueError, zipfile.BadZipFile):
            continue
        for el in root.iter():
            if not isinstance(el.tag, str):
                continue
            e_seen.add(local(el.tag))
            for a in el.attrib:
                a_seen.add(local(a))
    for x in e_seen:
        elems[x] += 1
    for x in a_seen:
        attrs[x] += 1


def file_names_from(fileobj, elems, attrs, depth):
    """Names of a package held in memory, same rules as file_names."""
    file_names(fileobj, elems, attrs, depth)


def read_list(path):
    with open(path, encoding="utf-8") as f:
        return [l.strip() for l in f if l.strip()]


def learn(paths):
    elems, attrs = collections.Counter(), collections.Counter()
    for p in paths:
        file_names(p, elems, attrs)
    return elems, attrs


def write(path, names):
    with open(path, "w", encoding="utf-8") as f:
        for n in sorted(names):
            f.write(n + "\n")


def load_tokens(path):
    with open(path, encoding="utf-8") as f:
        return set(l.strip() for l in f if l.strip())


def main(argv):
    if len(argv) >= 4 and argv[1] == "learn":
        elems, attrs = learn(read_list(argv[2]))
        out = argv[3]
        os.makedirs(out, exist_ok=True)
        e = [n for n, c in elems.items() if c >= MIN_FILES]
        a = [n for n, c in attrs.items() if c >= MIN_FILES]
        write(os.path.join(out, "ooxml_observed_elems.txt"), e)
        write(os.path.join(out, "ooxml_observed_attrs.txt"), a)
        print("elements %d attributes %d (files seen in >= %d)" % (len(e), len(a), MIN_FILES))
        return 0
    if len(argv) >= 4 and argv[1] == "coverage":
        elems, attrs = learn(read_list(argv[2]))
        tokens = load_tokens(argv[3])
        for label, c in (("elements", elems), ("attributes", attrs)):
            names = [n for n, k in c.items() if k >= MIN_FILES]
            inl = [n for n in names if n in tokens]
            only = sorted(n for n in names if n not in tokens)
            print("%s: %d names seen in >=%d files, %d in LibreOffice list, %d corpus only"
                  % (label, len(names), MIN_FILES, len(inl), len(only)))
            print("  corpus only: " + " ".join(only))
        return 0
    print(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
