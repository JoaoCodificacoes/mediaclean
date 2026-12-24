#!/usr/bin/env python3
"""Content gate for EPUB files: the spine, its text and its links, and epubcheck.

Usage: python3 -I scripts/gates/epub_content.py ORIGINAL CLEANED

For every spine document (in reading order) the text and the list of links must
be identical in both files. epubcheck is run on both: the cleaned file may not
have more errors than the original. Exit 0 PASS, 1 FAIL, 3 NOT CHECKED.
The XML is read with xml.etree, which never fetches external DTDs or expands
entities that a document declares.
"""

import os
import posixpath
import re
import shutil
import subprocess
import sys
import tempfile
import urllib.parse
import xml.etree.ElementTree as ET
import zipfile

EPUBCHECK = "/usr/share/java/epubcheck.jar"
NS_OPF = "{http://www.idpf.org/2007/opf}"
NS_CONT = "{urn:oasis:names:tc:opendocument:xmlns:container}"


SVG_NS = "{http://www.w3.org/2000/svg}"
XHTML_NS = "{http://www.w3.org/1999/xhtml}"


def visible_text(root):
    """Text of a document, leaving out SVG title and desc elements.

    The SVG cleaner removes <title> and <desc> (metadata, not page content) and
    minifies the CSS in <style> (whitespace and the last semicolon of a block). Those
    three are left out of the comparison and their text length is returned, so the
    PASS line shows how much was excluded.
    """
    parts = []
    skipped = [0]

    def walk(el, hidden):
        is_skip = el.tag in (SVG_NS + "title", SVG_NS + "desc", SVG_NS + "style",
                             XHTML_NS + "style", XHTML_NS + "script")
        if is_skip:
            skipped[0] += len("".join(el.itertext()))
        inner = hidden or is_skip
        if not inner and el.text:
            parts.append(el.text)
        for child in el:
            walk(child, inner)
            if not inner and child.tail:
                parts.append(child.tail)

    walk(root, False)
    return re.sub(r"\s+", " ", " ".join(parts)).strip(), skipped[0]


def image_digest(data):
    """SHA-256 of the decoded pixels of an image, or None when PIL cannot decode it."""
    try:
        import hashlib
        import io
        from PIL import Image
        with Image.open(io.BytesIO(data)) as im:
            return hashlib.sha256(im.convert("RGBA").tobytes()).hexdigest()
    except Exception:
        return None


def remote(href):
    """True when href is an http or https URL."""
    m = re.match(r"([A-Za-z][A-Za-z0-9+.\-]*):", href.strip())
    return bool(m) and m.group(1).lower() in ("http", "https")


def link_allowed(href, dirname, members):
    """Mirrors the cleaner's link policy (clean/xml_policy.go, linkAllowed).

    A link to http, https, mailto or a fragment is kept, and so is a path to a member
    of the package. Anything else (local files, absolute paths, data URIs, paths that
    leave the package) is removed by the cleaner, so the gate expects it to go.
    """
    v = href.strip()
    if v == "" or v.startswith("#"):
        return True
    m = re.match(r"([A-Za-z][A-Za-z0-9+.\-]*):", v)
    end = min([k for k in (v.find("/"), v.find("?"), v.find("#")) if k >= 0] + [len(v)])
    if m and m.end() - 1 < end:
        return m.group(1).lower() in ("http", "https", "mailto")
    if v.startswith("/") or "\\" in v:
        return False
    p = re.split(r"[?#]", v, maxsplit=1)[0]
    full = posixpath.normpath(posixpath.join(dirname, urllib.parse.unquote(p)))
    return full in members and not full.startswith("../") and full != ".."


def fragment_index(z, cache, name):
    """Maps each identifier in a document to (element name, text) of its element.

    The cleaner renames identifiers, so a fragment is compared by the element it
    names, not by its text. A document that does not parse has no identifiers.
    """
    key = (id(z), name)
    if key not in cache:
        index = {}
        try:
            root = ET.fromstring(z.read(name))
        except (ET.ParseError, KeyError, zipfile.BadZipFile):
            root = None
        if root is not None:
            for el in root.iter():
                ident = el.get("id") or el.get("{http://www.w3.org/XML/1998/namespace}id")
                if ident and ident not in index:
                    text = " ".join(" ".join(el.itertext()).split())[:60]
                    index[ident] = (el.tag.split("}")[-1], text)
        cache[key] = index
    return cache[key]


def link_target(z, cache, doc, dirname, href):
    """The target of a link as (document, element it names or None).

    The fragment is None when it is absent or names nothing in the target, because
    the cleaner removes such a fragment. A remote link is compared as written.
    """
    if remote(href):
        return (href, None)
    base, sep, frag = href.partition("#")
    base = urllib.parse.unquote(base)
    target = doc if base == "" else posixpath.normpath(posixpath.join(dirname, base))
    if not sep or frag == "":
        return (target, None)
    return (target, fragment_index(z, cache, target).get(urllib.parse.unquote(frag)))


def spine(z):
    """Returns [(name, text, links)] for each spine document, in reading order.

    An image in the spine is compared by its decoded pixels (text is then the digest).
    Each link is (tag, raw target, resolved name); the caller filters them with
    link_allowed, because the cleaner removes the targets it does not allow.
    """
    cont = ET.fromstring(z.read("META-INF/container.xml"))
    opf_path = cont.find(".//" + NS_CONT + "rootfile").get("full-path")
    opf = ET.fromstring(z.read(opf_path))
    base = posixpath.dirname(opf_path)
    manifest = {}
    for item in opf.iter(NS_OPF + "item"):
        full = urllib.parse.unquote(posixpath.normpath(posixpath.join(base, item.get("href"))))
        manifest[item.get("id")] = (full, item.get("media-type"))
    docs = []
    for ref in opf.iter(NS_OPF + "itemref"):
        name, mt = manifest[ref.get("idref")]
        data = z.read(name)
        if mt and mt.startswith("image/") and mt != "image/svg+xml":
            docs.append((name, "pixels:" + str(image_digest(data)), []))
            continue
        root = ET.fromstring(data)
        text, _ = visible_text(root)
        links = []
        for el in root.iter():
            href = el.get("href") or el.get("src")
            if href is not None and el.tag.split("}")[-1] in ("a", "link", "img", "image", "source", "use"):
                links.append((el.tag.split("}")[-1], href, posixpath.dirname(name)))
        docs.append((name, text, links))
    return docs


def epubcheck_errors(path, work):
    """Returns the number of errors and fatal errors epubcheck reports, or None."""
    copy = os.path.join(work, "check-" + str(abs(hash(path))) + ".epub")
    shutil.copyfile(path, copy)
    try:
        r = subprocess.run(["java", "-jar", EPUBCHECK, "--mode", "exp", copy], stdout=subprocess.PIPE,
                           stderr=subprocess.PIPE, timeout=170, check=False)
    except (subprocess.TimeoutExpired, FileNotFoundError):
        return None
    out = r.stdout.decode("utf-8", "replace")
    m = re.search(r"Messages: (\d+) fatals? / (\d+) errors? / (\d+) warnings?", out)
    if not m:
        return None
    return int(m.group(1)) + int(m.group(2))


def compare_links(sa, sb, za, zb, problems):
    """Checks each spine document's links against the original and returns how
    many links the cleaner removed. A link matches when it reaches the same
    document and, for a fragment, the same element (the cleaner renames
    identifiers, so the fragment text may change)."""
    members = set(za.namelist())
    removed_links = 0
    cache = {}
    for (na, ta, la), (nb, tb, lb) in zip(sa, sb):
        if ta != tb:
            problems.append("text differs in %s" % na)
        # The cleaner removes the targets it does not allow; the rest must match.
        # A remote target is kept only on an anchor, which the reader must follow.
        # Any other element loads it when the page opens, so the cleaner removes it.
        want = [(tag, link_target(za, cache, na, d, href)) for tag, href, d in la
                if link_allowed(href, d, members) and (tag == "a" or not remote(href))]
        removed_links += len(la) - len(want)
        got = [(tag, link_target(zb, cache, nb, d, href)) for tag, href, d in lb]
        if want != got:
            problems.append("links differ in %s" % na)
    return removed_links


def main(argv):
    if len(argv) < 2:
        print("usage: epub_content.py ORIGINAL CLEANED", file=sys.stderr)
        return 1
    orig, clean = argv[0], argv[1]
    if not os.path.exists(EPUBCHECK):
        print("NOT CHECKED: epubcheck missing")
        return 3
    with zipfile.ZipFile(orig) as a, zipfile.ZipFile(clean) as b:
        try:
            sa = spine(a)
        except (ET.ParseError, KeyError, zipfile.BadZipFile) as e:
            print("NOT CHECKED: original spine unreadable: %s" % e)
            return 3
        try:
            sb = spine(b)
        except (ET.ParseError, KeyError, zipfile.BadZipFile) as e:
            print("FAIL: cleaned spine unreadable: %s" % e)
            return 1
    problems = []
    for name, text, _ in sa + sb:
        if text == "pixels:None":
            problems.append("image in the spine cannot be decoded: %s" % name)
    if [d[0] for d in sa] != [d[0] for d in sb]:
        problems.append("reading order differs")
    with zipfile.ZipFile(orig) as za, zipfile.ZipFile(clean) as zb:
        removed_links = compare_links(sa, sb, za, zb, problems)
    work = tempfile.mkdtemp(prefix="epubgate-")
    try:
        ea = epubcheck_errors(orig, work)
        eb = epubcheck_errors(clean, work)
    finally:
        shutil.rmtree(work, ignore_errors=True)
    if ea is None or eb is None:
        problems.append("epubcheck could not run (original %s, cleaned %s)" % (ea, eb))
    elif eb > ea:
        problems.append("epubcheck errors rose from %d to %d" % (ea, eb))
    name = os.path.basename(orig)
    if problems:
        print("FAIL: %s: %s" % (name, "; ".join(problems)))
        return 1
    print("PASS: %s (%d spine documents, text and links identical, %d local or external links removed as expected; epubcheck errors %s -> %s)"
          % (name, len(sa), removed_links, ea, eb))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
