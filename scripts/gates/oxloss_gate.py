#!/usr/bin/env python3
"""Lists the visible text and attribute values that cleaning loses, and fails on any
loss that is not on the allowlist.

Usage:
  oxloss_gate.py [--list] ORIGINAL CLEANED

A loss is counted per key over every XML part present in both files:
  ELEMENT          non-blank text of an element (its own text)
  ELEMENT/tail     non-blank text after an element's end tag
  ELEMENT@ATTR     an attribute with a non-empty value
  ELEMENT@ATTR=    an attribute whose value is empty
  ELEMENT{}        an element with no text, children or attributes; a rise in this count
                   means cleaning left an element empty (an emptied value)
Counts are compared, not values, so a renamed value (a generated style name in
place of an original one) is not a loss: the count stays the same. A key whose
count drops is a loss; a key whose empty-value count rises is an emptied value.
Members removed from the package are reported as member:EXT.

The allowlist is scripts/gates/oxloss_allow.txt. Each non-comment line is
  FORMAT KEY_PATTERN REASON
FORMAT is odf (every OpenDocument type), epub or any; KEY_PATTERN is an fnmatch pattern over the
key (element names are local names). A reason is required. Exit status is 1 when
a loss or an emptied value has no matching line.
"""
import collections
import fnmatch
import os
import sys
import zipfile
import xml.etree.ElementTree as ET

ALLOW = os.path.join(os.path.dirname(os.path.abspath(__file__)), "oxloss_allow.txt")
XML_SUFFIXES = (".xml", ".xhtml", ".html", ".htm", ".opf", ".ncx", ".svg", ".rdf")


def local(tag):
    """The local name of a qualified tag or attribute name."""
    return tag.rsplit("}", 1)[-1]


def is_xml_member(name):
    """True for a member whose text the gate compares."""
    return name.lower().endswith(XML_SUFFIXES) and not name.startswith("META-INF/")


def facts(data):
    """Counts the keys of one XML part, and an example value for each key."""
    count = collections.Counter()
    example = {}
    root = ET.fromstring(data)
    for el in root.iter():
        tag = local(el.tag)
        if el.text and el.text.strip():
            count[tag] += 1
            example.setdefault(tag, el.text.strip()[:60])
        for child in el:
            if child.tail and child.tail.strip():
                count[tag + "/tail"] += 1
                example.setdefault(tag + "/tail", child.tail.strip()[:60])
        if not (el.text and el.text.strip()) and len(el) == 0 and not el.attrib:
            count[tag + "{}"] += 1
            example.setdefault(tag + "{}", "")
        for name, value in el.attrib.items():
            key = "%s@%s" % (tag, local(name))
            if value == "":
                count[key + "="] += 1
                example.setdefault(key + "=", "")
            else:
                count[key] += 1
                example.setdefault(key, value[:60])
    return count, example


def losses(orig, clean):
    """Returns (lost, emptied, removed_members) for a pair of packages.

    lost and emptied map a key to (count lost, example from the original)."""
    lost = collections.Counter()
    emptied = collections.Counter()
    example = {}
    with zipfile.ZipFile(orig) as a, zipfile.ZipFile(clean) as b:
        bn = set(b.namelist())
        removed = collections.Counter()
        for name in a.namelist():
            if name not in bn:
                if not name.endswith("/"):
                    removed["member:" + member_kind(name)] += 1
                    example.setdefault("member:" + member_kind(name), name)
                continue
            if not is_xml_member(name):
                continue
            try:
                ca, ea = facts(a.read(name))
                cb, _ = facts(b.read(name))
            except ET.ParseError:
                continue
            for key in set(ca) | set(cb):
                if key.endswith("{}"):
                    # An element left empty by cleaning: it was not empty before.
                    d = cb[key] - ca[key]
                    if d > 0:
                        emptied[key] += d
                        example.setdefault(key, name)
                    continue
                if key.endswith("="):
                    d = cb[key] - ca[key]
                    if d > 0:
                        emptied[key] += d
                        example.setdefault(key, ea.get(key, ""))
                    continue
                if cb[key] < ca[key]:
                    lost[key] += ca[key] - cb[key]
                    example.setdefault(key, "%s: %s" % (name, ea.get(key, "")))
    return lost, emptied, removed, example


def member_kind(name):
    """Groups a removed member by its folder and extension, e.g. Thumbnails/png."""
    folder = name.split("/", 1)[0] if "/" in name else ""
    return "%s/%s" % (folder, name.rsplit(".", 1)[-1].lower()) if "." in name else folder + "/-"


def allowed(fmt, key, rules):
    """True when an allowlist line covers the key for this format."""
    for f, pattern in rules:
        if f in (fmt, "any") and fnmatch.fnmatchcase(key, pattern):
            return True
    return False


def load_allow():
    """Reads the allowlist into (format, pattern) pairs."""
    rules = []
    with open(ALLOW, encoding="utf8") as fh:
        for raw in fh:
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            parts = line.split(None, 2)
            if len(parts) < 3:
                raise SystemExit("allowlist line needs a format, a key and a reason: %r" % line)
            rules.append((parts[0], parts[1]))
    return rules


def fmt_of(path):
    """The format named by the file extension."""
    ext = path.rsplit(".", 1)[-1].lower()
    if ext in ("odt", "ods", "odp", "odg", "ott", "ots", "otp", "otg"):
        return "odf"
    return "epub" if ext == "epub" else "any"


def selftest():
    """Checks the gate on three planted pairs: an unlisted loss fails, an identical
    copy passes, and a renamed value passes (the count is kept)."""
    import tempfile
    body = ('<?xml version="1.0"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"'
            ' xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">'
            '<text:p text:style-name="P1">Visible sentence</text:p></office:document-content>')
    renamed = body.replace('P1', 'n1')
    lost = body.replace('Visible sentence', '')
    cases = [(body, 0), (renamed, 0), (lost, 1)]
    with tempfile.TemporaryDirectory() as t:
        def pack(name, text):
            path = os.path.join(t, name)
            with zipfile.ZipFile(path, "w") as z:
                z.writestr("content.xml", text)
            return path
        orig = pack("orig.odt", body)
        for i, (text, want) in enumerate(cases):
            clean = pack("clean%d.odt" % i, text)
            lost_, emptied, removed, _ = losses(orig, clean)
            fails = bool(lost_ or emptied or removed) and any(
                not allowed("odf", k, load_allow()) for k in list(lost_) + list(emptied) + list(removed))
            got = 1 if fails else 0
            if got != want:
                print("SELFTEST FAIL case %d: got %d want %d" % (i, got, want))
                return 1
    print("SELFTEST PASS: a planted loss fails, a copy and a rename pass")
    return 0


def main(argv):
    if "--selftest" in argv:
        return selftest()
    show = "--list" in argv
    argv = [a for a in argv if a != "--list"]
    if len(argv) != 2:
        print("usage: oxloss_gate.py [--list] ORIGINAL CLEANED", file=sys.stderr)
        return 2
    orig, clean = argv
    fmt = fmt_of(orig)
    lost, emptied, removed, example = losses(orig, clean)
    rules = load_allow()
    bad = []
    for key in sorted(lost):
        if show:
            print("LOST %s %d e.g. %r" % (key, lost[key], example.get(key, "")))
        if not allowed(fmt, key, rules):
            bad.append("lost %s x%d e.g. %r" % (key, lost[key], example.get(key, "")))
    for key in sorted(emptied):
        if show:
            print("EMPTIED %s %d" % (key, emptied[key]))
        if not allowed(fmt, key, rules):
            bad.append("emptied %s x%d" % (key, emptied[key]))
    for key in sorted(removed):
        if show:
            print("REMOVED %s %d e.g. %s" % (key, removed[key], example.get(key, "")))
        if not allowed(fmt, key, rules):
            bad.append("removed %s x%d" % (key, removed[key]))
    name = os.path.basename(orig)
    if bad:
        print("FAIL: %s: %d unlisted loss(es): %s" % (name, len(bad), "; ".join(bad[:8])))
        return 1
    print("PASS: %s: %d kinds lost, all listed in oxloss_allow.txt" % (name, len(lost) + len(emptied) + len(removed)))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
