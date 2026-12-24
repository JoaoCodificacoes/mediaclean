#!/usr/bin/env python3
"""Check that references into the package survive cleaning unchanged.

Usage: package_links.py ORIGINAL CLEANED

A reference is an attribute or element value that names a member of the
original package: href, src, data, poster, xlink:href, a guide or NCX content
target, an audio or video source, or a url() or @import in CSS. Its target is
the member after removing the fragment and the query and decoding the path.
When the target is a member of the original package, the cleaned file must
still hold the same reference, unchanged, in the same document, and the target
member must still exist. Anything else (external links, fragments only, local
files that are not members) is the link policy's business, and is not counted
here.

Only documents the package lists are checked: the EPUB manifest items, the OPF
and the container, or the members listed in META-INF/manifest.xml of an
OpenDocument file. A member the package does not list is removed on purpose
(it is not part of the publication), so its references are not counted, and
the number of such members is printed. A target is required to survive only
when the package lists it.

Two exceptions are named: a link element in the OPF metadata (for example a link
to a sidecar metadata file, which can hold the original metadata) and the links
of an OPF collection are removed on purpose. The gate prints the count of the
links it did not require to survive.

This gate is independent of the cleaner's link rule: it does not read
clean/xml_policy.go and does not decide which schemes are allowed. It decides
only whether a reference resolves to a listed member.

Exit 0 PASS (prints the number of references checked), 1 FAIL (prints each
missing reference), 2 usage error. Run with -I: the files are untrusted and
are only read.
"""
import collections
import posixpath
import re
import sys
import urllib.parse
import zipfile
import xml.etree.ElementTree as ET

XLINK = "{http://www.w3.org/1999/xlink}"
LINK_ATTRS = {"href", "src", "data", "poster", XLINK + "href"}
CSS_URL = re.compile(r"url\(\s*(['\"]?)([^'\")]*)\1\s*\)", re.I)
CSS_IMPORT = re.compile(r"@import\s+(?:url\(\s*)?(['\"])([^'\"]*)\1", re.I)


def members(path):
    with zipfile.ZipFile(path) as z:
        return {n: z.read(n) for n in z.namelist() if not n.endswith("/")}


def resolve(doc, value, names):
    """Return the member a reference names, or None when it names none."""
    v = value.strip()
    if v == "" or v.startswith("#"):
        return None
    base = v.split("#", 1)[0].split("?", 1)[0]
    if re.match(r"[A-Za-z][A-Za-z0-9+.\-]*:", base) or base.startswith("/"):
        return None
    target = posixpath.normpath(posixpath.join(posixpath.dirname(doc), urllib.parse.unquote(base)))
    return target if target in names else None


def listed(names, orig):
    """Return the set of members the package lists, and the OPF path if any."""
    out = set()
    if "META-INF/manifest.xml" in names:
        root = ET.fromstring(orig["META-INF/manifest.xml"])
        for e in root.iter():
            for attr, value in e.attrib.items():
                if attr.endswith("full-path"):
                    out.add(value)
        out.update({"mimetype", "META-INF/manifest.xml"})
        return out, None
    opf = next((n for n in names if n.lower().endswith(".opf")), None)
    if opf is None:
        return out, None
    out.add(opf)
    if "META-INF/container.xml" in names:
        out.add("META-INF/container.xml")
    root = ET.fromstring(orig[opf])
    base = posixpath.dirname(opf)
    for e in root.iter():
        if e.tag.split("}", 1)[-1] == "item" and e.get("href"):
            out.add(posixpath.normpath(posixpath.join(base, urllib.parse.unquote(e.get("href").split("#", 1)[0]))))
    return out, opf


def metadata_links(data):
    """Count the link elements in the OPF metadata."""
    root = ET.fromstring(data)
    count = 0
    for md in root.iter():
        if md.tag.split("}", 1)[-1] != "metadata":
            continue
        count += sum(1 for c in md if c.tag.split("}", 1)[-1] == "link")
    return count


def references(name, data):
    """Yield (local name, value) for every reference in the document."""
    if name.lower().endswith(".css"):
        text = data.decode("utf-8", "replace")
        for m in CSS_URL.finditer(text):
            yield ("css-url", m.group(2))
        for m in CSS_IMPORT.finditer(text):
            yield ("css-import", m.group(2))
        return
    try:
        root = ET.fromstring(data)
    except ET.ParseError:
        return
    meta_children = set()
    for md in root.iter():
        if md.tag.split("}", 1)[-1] in ("metadata", "collection"):
            meta_children.update(id(c) for c in md)
    for e in root.iter():
        local = e.tag.split("}", 1)[-1]
        if id(e) in meta_children and local == "link":
            if e.get("href") is not None:
                yield ("metadata-link", e.get("href"))
            continue
        for attr, value in e.attrib.items():
            if attr in LINK_ATTRS:
                yield (attr.replace(XLINK, "xlink:"), value)
        # NCX content and page targets, and OPF guide references, name the
        # target in an attribute that is not in LINK_ATTRS.
        if local in ("content", "reference") and "src" in e.attrib:
            yield ("src", e.attrib["src"])


def reach(files, doc, value):
    """What a reference reaches: (document, element) for a fragment, where the
    element is (tag, text) of the element with that identifier, and
    (document, None) for a reference without one. The cleaner renames
    identifiers, so a fragment is compared by the element it reaches."""
    v = value.strip()
    base, sep, frag = v.partition("#")
    base = urllib.parse.unquote(base.split("?", 1)[0])
    target = doc if base == "" else posixpath.normpath(posixpath.join(posixpath.dirname(doc), base))
    if not sep or frag == "" or target not in files:
        return (target, None)
    try:
        root = ET.fromstring(files[target])
    except ET.ParseError:
        return (target, None)
    want = urllib.parse.unquote(frag)
    for el in root.iter():
        if el.get("id") == want or el.get("{http://www.w3.org/XML/1998/namespace}id") == want:
            return (target, (el.tag.rsplit("}", 1)[-1], " ".join(" ".join(el.itertext()).split())[:60]))
    return (target, None)


def main(argv):
    if len(argv) != 3:
        print(__doc__)
        return 2
    orig = members(argv[1])
    clean = members(argv[2])
    names = set(orig)
    package, opf = listed(names, orig)
    missing = []
    checked = 0
    unlisted_docs = 0
    meta_links = 0
    if opf is not None:
        meta_links = metadata_links(orig[opf])
    for name, data in sorted(orig.items()):
        if not name.lower().endswith((".xhtml", ".html", ".htm", ".xml", ".opf", ".ncx",
                                      ".svg", ".smil", ".css")) and not name.endswith(".xml"):
            continue
        if name not in package:
            unlisted_docs += 1
            continue
        wanted = collections.Counter()
        for kind, value in references(name, data):
            target = resolve(name, value, names)
            if target is None:
                continue
            if kind != "metadata-link":
                checked += 1
            wanted[(kind, value)] += 1
        if not wanted:
            continue
        if name not in clean:
            missing.append(f"{name}: document removed; {sum(wanted.values())} references lost")
            continue
        have = collections.Counter(references(name, clean[name]))
        # A fragment is kept when the same kind of reference reaches the same element.
        reached_clean = collections.Counter(
            (kind, reach(clean, name, v)) for kind, v in references(name, clean[name]))
        for key, n in wanted.items():
            if key[0] == "metadata-link":
                continue  # removed on purpose, counted in the note below
            if "#" in key[1]:
                got = reached_clean[(key[0], reach(orig, name, key[1]))]
                if got < n:
                    missing.append(f"{name}: {key[0]}={key[1]!r} does not reach its element in the cleaned file ({n - got} missing)")
            elif have[key] < n:
                missing.append(f"{name}: {key[0]}={key[1]!r} not kept ({n - have[key]} missing)")
        for key in wanted:
            target = resolve(name, key[1], names)
            if target is not None and target in package and target not in clean:
                missing.append(f"{name}: target {target} removed from the package")
    note = f"; {unlisted_docs} unlisted documents not checked; {meta_links} OPF metadata links removed on purpose"
    if missing:
        for m in missing:
            print("FAIL", m)
        print(f"FAIL {len(missing)} reference problems in {checked} references{note}")
        return 1
    print(f"PASS {checked} references into the package kept unchanged{note}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
