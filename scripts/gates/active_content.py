"""Checks that a cleaned ODF or EPUB file holds no active content that the cleaner must
remove, and reports how much active content the original held.

Usage: python3 -I scripts/gates/active_content.py ORIGINAL CLEANED

Checked in every XML part of the cleaned file:
- a remote (http or https) target on any element other than a hyperlink (an anchor):
  images, plugins, OLE objects, linked sections and sheets, remote stylesheets and scripts;
- a form control or XHTML form with a remote submit target (action or xlink:href);
- an XHTML meta element with http-equiv="refresh";
- an inline event handler attribute (on...) on an XHTML or SVG element;
- an ODF DDE source or DDE link element;
- an ODF event listener whose target is neither a fragment nor a member of the package.
Inline scripts and macros are kept by default and listed by the cleaner; the gate does not
require their removal. It prints how many the original and the cleaned file hold.

Exit 0 PASS, 1 FAIL, 2 usage or unreadable input.
"""
import posixpath
import sys
import zipfile
import xml.etree.ElementTree as ET

REMOTE = ("http://", "https://")
DDE = {"dde-source", "dde-link", "dde-connection-decls"}
KINDS = ("remote", "form", "refresh", "handler", "dde", "listener")


def local(name):
    return name.split("}", 1)[-1]


def is_remote(v):
    return v.strip().lower().startswith(REMOTE)


def scan(data, part, package):
    """Counts each kind of active content in one XML part."""
    counts = dict.fromkeys(KINDS, 0)
    try:
        root = ET.fromstring(data)
    except ET.ParseError:
        return counts
    base = posixpath.dirname(part)
    for e in root.iter():
        name = local(e.tag)
        if name in DDE:
            counts["dde"] += 1
        if name == "meta" and (e.get("http-equiv") or "").strip().lower() == "refresh":
            counts["refresh"] += 1
        if name == "event-listener":
            target = e.get("{http://www.w3.org/1999/xlink}href")
            if target and not target.startswith("#") and not is_remote(target):
                path = posixpath.normpath(posixpath.join(base, target.split("#", 1)[0]))
                if path not in package:
                    counts["listener"] += 1
        anchor = name == "a"
        for k, v in e.attrib.items():
            key = local(k)
            if key.lower().startswith("on") and not k.startswith("{"):
                counts["handler"] += 1
            if key in ("href", "src", "data", "poster", "action") and is_remote(v) and not anchor:
                if key == "action" or name in ("form", "form-control"):
                    counts["form"] += 1
                else:
                    counts["remote"] += 1
    return counts


def scan_package(z):
    names = set(z.namelist())
    totals = dict.fromkeys(KINDS, 0)
    where = []
    for name in sorted(names):
        if not name.lower().endswith((".xhtml", ".html", ".htm", ".xml", ".opf", ".ncx", ".svg")):
            continue
        counts = scan(z.read(name), name, names)
        for k, n in counts.items():
            totals[k] += n
            if n:
                where.append((name, k, n))
    return totals, where


def main(argv):
    if len(argv) != 2:
        print("usage: active_content.py ORIGINAL CLEANED", file=sys.stderr)
        return 2
    try:
        with zipfile.ZipFile(argv[0]) as zo, zipfile.ZipFile(argv[1]) as zc:
            orig, _ = scan_package(zo)
            clean, where = scan_package(zc)
    except (OSError, zipfile.BadZipFile) as err:
        print("NOT CHECKED: %s" % err)
        return 2
    summary = "original %s; cleaned %s" % (
        ", ".join("%s=%d" % (k, orig[k]) for k in KINDS if orig[k]) or "none",
        ", ".join("%s=%d" % (k, clean[k]) for k in KINDS if clean[k]) or "none")
    if where:
        for name, k, n in where:
            print("FAIL %s: %d %s" % (name, n, k))
        print("FAIL %d active-content items left; %s" % (sum(n for _, _, n in where), summary))
        return 1
    print("PASS no active content left that the cleaner must remove; %s" % summary)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
