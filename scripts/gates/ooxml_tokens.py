#!/usr/bin/env python3
"""Extract the OOXML token table from LibreOffice's OOXML importer.

Usage: python3 -I scripts/gates/ooxml_tokens.py LIBRARY OUT

The library (libooxlo.so, LibreOffice 24.2) holds its token names as an array
of pointers. The linker merges string tails, so a plain string search misses
short names. This script follows the relocations: each pointer in the array
is resolved to its string, and the contiguous run of strings that contains
the token "delText" is the table. Output is sorted, one name per line.

Only names are written. No code from the library is copied.
"""

import struct
import sys


def main(lib, out):
    d = open(lib, "rb").read()
    shoff = struct.unpack_from("<Q", d, 40)[0]
    es, n, _ = struct.unpack_from("<HHH", d, 58)
    sec = [struct.unpack_from("<IIQQQQIIQQ", d, shoff + i * es) for i in range(n)]

    def off(v):
        for s in sec:
            if s[1] != 8 and s[3] and s[3] <= v < s[3] + s[5]:
                return v - s[3] + s[4]
        return None

    def name(v):
        o = off(v)
        if o is None:
            return None
        b = d[o:d.index(b"\0", o)]
        try:
            t = b.decode("ascii")
        except UnicodeDecodeError:
            return None
        return t if len(t) < 80 and t.isprintable() else None

    rel = {}
    for s in sec:
        if s[1] == 4:  # SHT_RELA
            for o in range(s[4], s[4] + s[5], 24):
                a, i, add = struct.unpack_from("<QQq", d, o)
                if i & 0xFFFFFFFF == 8:  # R_*_RELATIVE
                    rel[a] = add

    runs, cur, prev = [], [], None
    for a in sorted(rel):
        t = name(rel[a])
        if t is None or (prev is not None and a != prev + 8):
            if len(cur) > 500:
                runs.append(cur)
            cur = []
        if t is not None:
            cur.append(t)
        prev = a
    if len(cur) > 500:
        runs.append(cur)

    table = next((r for r in runs if "delText" in r), None)
    if table is None:
        sys.exit("token table not found")
    names = sorted(set(table))
    with open(out, "w", encoding="ascii") as f:
        f.write("\n".join(names) + "\n")
    print(f"{len(names)} names written")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2])
