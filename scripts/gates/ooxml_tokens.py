#!/usr/bin/env python3
"""Extracts the OOXML name list from LibreOffice's OOXML importer library.

  python3 -I scripts/gates/ooxml_tokens.py [LIBRARY] > clean/ooxml_tokens.txt

The importer keeps its token names (XML element and attribute names, enum
values) as NUL-terminated strings in one read-only data region. This script
reads that region by file offset and writes the names that start with a
lowercase letter, sorted, one per line. Only names are kept; no code or
other data is copied.

Provenance: LibreOffice 24.2.7.2, libooxlo.so, window 0x4a3000-0x4b8000 (chosen
where the corpus names cluster). The region is not a clean table: it also holds
some UNO property names and enum values, so the list is a superset of the
OOXML names. Names that occur only as suffixes of longer strings (linker tail
merging) are not extracted. The corpus's own observed names are checked
separately in clean/ooxml_vocab_table.go.
"""
import re
import sys

DEFAULT = "/usr/lib/libreoffice/program/libooxlo.so"
LO = 0x4A3000
HI = 0x4B8000


def main(argv):
    path = argv[1] if len(argv) > 1 else DEFAULT
    with open(path, "rb") as f:
        data = f.read()
    region = data[LO:HI]
    names = set(m.decode() for m in re.findall(rb"[A-Za-z][A-Za-z0-9]*(?=\x00)", region))
    for n in sorted(x for x in names if x[0].islower()):
        sys.stdout.write(n + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
