#!/usr/bin/env python3
"""Torrent gate: an independent bencode reader checks the cleaned .torrent.

The reader below is written from the BitTorrent specification, not from the
Go cleaner, so a bug in clean/torrent.go cannot pass its own check. When the
libtorrent Python binding is importable, its info-hash is compared too.

    python3 -I scripts/gates/torrent.py MEDIACLEAN_BINARY FILE...

Each file gets one verdict: PASS, REFUSED (the cleaner refused with a typed
error), NOT CHECKED (a tool is missing), or FAIL. Exit status 1 on any FAIL.
Run with -I: the directory of this script is not put on the import path.
"""
import hashlib
import os
import re
import subprocess
import sys
import tempfile

# Top-level keys a cleaned torrent may carry.
ALLOWED_TOP = {b"announce", b"announce-list", b"url-list", b"httpseeds",
               b"nodes", b"piece layers", b"info", b"encoding"}
# Keys that must never survive cleaning.
DENIED_TOP = {b"creation date", b"created by", b"comment", b"comment.utf-8",
              b"publisher", b"publisher.utf-8", b"publisher-url", b"publisher-url.utf-8"}
# Query parameter names that carry passkeys or logins.
SENSITIVE = {b"passkey", b"pass", b"password", b"pwd", b"key", b"authkey", b"auth",
             b"token", b"secret", b"uid", b"user", b"username", b"session"}


class BencodeError(Exception):
    pass


class Reader:
    """A strict bencode reader that keeps the byte span of every value."""

    def __init__(self, data):
        self.d = data
        self.i = 0

    def value(self):
        if self.i >= len(self.d):
            raise BencodeError("truncated")
        c = self.d[self.i:self.i + 1]
        if c == b"i":
            return self.integer()
        if c.isdigit():
            return self.string()
        if c == b"l":
            return self.container(b"l")
        if c == b"d":
            return self.container(b"d")
        raise BencodeError("bad token at %d" % self.i)

    def integer(self):
        start = self.i
        m = re.compile(rb"i(-?(0|[1-9][0-9]*))e").match(self.d, self.i)
        if not m:
            raise BencodeError("bad integer at %d" % self.i)
        self.i = m.end()
        return ("int", self.d[start:self.i], None)

    def string(self):
        m = re.compile(rb"(0|[1-9][0-9]*):").match(self.d, self.i)
        if not m:
            raise BencodeError("bad string length at %d" % self.i)
        n = int(m.group(1))
        start = self.i
        begin = m.end()
        if begin + n > len(self.d):
            raise BencodeError("string past the end")
        self.i = begin + n
        return ("str", self.d[begin:self.i], self.d[start:self.i])

    def container(self, opener):
        start = self.i
        self.i += 1
        items = []
        prev = None
        while True:
            if self.i >= len(self.d):
                raise BencodeError("unterminated container")
            if self.d[self.i:self.i + 1] == b"e":
                self.i += 1
                break
            if opener == b"d":
                key = self.string()
                if prev is not None and key[1] <= prev:
                    raise BencodeError("dictionary keys not sorted or repeated")
                prev = key[1]
                val = self.value()
                items.append((key[1], val))
            else:
                items.append(self.value())
        kind = "dict" if opener == b"d" else "list"
        return (kind, items, self.d[start:self.i])


def parse_torrent(data):
    """Returns (root dict as {key: value}, bytes after the root value)."""
    r = Reader(data)
    root = r.value()
    if root[0] != "dict":
        raise BencodeError("top level is not a dictionary")
    return dict(root[1]), data[r.i:]


def url_bad_parts(url):
    """Names of sensitive parts in a URL: userinfo or a sensitive query key."""
    bad = []
    m = re.match(rb"^[a-zA-Z][a-zA-Z0-9+.-]*://([^/?#]*)", url)
    if m and b"@" in m.group(1):
        bad.append("userinfo")
    q = re.search(rb"\?([^#]*)", url)
    if q:
        for p in q.group(1).split(b"&"):
            name = p.split(b"=", 1)[0].lower()
            if name in SENSITIVE:
                bad.append("query " + name.decode("ascii", "replace"))
    return bad


def check_output(orig, out):
    """Returns a list of problems. Empty means the output is a clean torrent."""
    problems = []
    try:
        root_in, _ = parse_torrent(orig)
        root, trailing = parse_torrent(out)
    except BencodeError as e:
        return ["output does not parse: %s" % e]
    if trailing:
        problems.append("%d bytes after the top-level dictionary" % len(trailing))
    for k in root:
        if k not in ALLOWED_TOP:
            problems.append("top-level key %r survived" % k)
    for k in DENIED_TOP:
        if k in root:
            problems.append("top-level key %r survived" % k)
    if b"info" not in root or root[b"info"][0] != "dict":
        return problems + ["no info dictionary in output"]
    info_in = root_in[b"info"][2]
    info_out = root[b"info"][2]
    if info_in != info_out:
        problems.append("info dictionary bytes changed")
    if hashlib.sha1(info_in).digest() != hashlib.sha1(info_out).digest():
        problems.append("info-hash changed")
    for key in (b"announce", b"url-list"):
        if key in root:
            urls = [root[key]] if root[key][0] == "str" else root[key][1]
            for u in urls:
                if u[0] == "str":
                    for bad in url_bad_parts(u[1]):
                        problems.append("%s still has %s" % (key.decode(), bad))
    if b"announce-list" in root:
        for tier in root[b"announce-list"][1]:
            for u in tier[1]:
                if u[0] == "str":
                    for bad in url_bad_parts(u[1]):
                        problems.append("announce-list still has %s" % bad)
    return problems


def libtorrent_hashes(data):
    try:
        import libtorrent as lt
    except ImportError:
        return None
    ti = lt.torrent_info(data)
    h = ti.info_hashes()
    return (str(h.v1) if h.has_v1() else None, str(h.v2) if h.has_v2() else None)


def cross_check(orig, out):
    """Compares libtorrent's info-hashes of the input and the output."""
    a = libtorrent_hashes(orig)
    if a is None:
        return None
    b = libtorrent_hashes(out)
    return a == b


def judge(cli, path, work):
    with open(path, "rb") as f:
        orig = f.read()
    out = os.path.join(work, "out.torrent")
    proc = subprocess.run([cli, path], capture_output=True, timeout=120)
    if proc.returncode == 2:
        return "REFUSED", "cleaner refused the file"
    stem, ext = os.path.splitext(path)
    cleaned = stem + ".cleaned" + ext
    if proc.returncode != 0 or not os.path.exists(cleaned):
        return "FAIL", "cleaner exit %d, no output" % proc.returncode
    os.replace(cleaned, out)
    with open(out, "rb") as f:
        data = f.read()
    problems = check_output(orig, data)
    lt = cross_check(orig, data)
    if lt is False:
        problems.append("libtorrent info-hash differs")
    if problems:
        return "FAIL", "; ".join(problems)
    note = "libtorrent agrees" if lt else "libtorrent not available: NOT CHECKED for the cross-check"
    return "PASS", "independent reader: structure, info bytes and info-hash match; " + note


def main(argv):
    if len(argv) < 2:
        print(__doc__)
        return 2
    cli, files = argv[0], argv[1:]
    fails = 0
    counts = {"PASS": 0, "REFUSED": 0, "FAIL": 0}
    for path in files:
        with tempfile.TemporaryDirectory() as work:
            src = os.path.join(work, os.path.basename(path))
            with open(path, "rb") as f, open(src, "wb") as g:
                g.write(f.read())
            verdict, msg = judge(cli, src, work)
        counts[verdict] = counts.get(verdict, 0) + 1
        print("%-8s %s: %s" % (verdict, os.path.basename(path), msg))
        if verdict == "FAIL":
            fails += 1
    print("summary: %d pass, %d refused, %d fail" % (counts["PASS"], counts["REFUSED"], counts["FAIL"]))
    return 1 if fails else 0


def selftest():
    """Bad outputs must fail the gate. Returns 0 when every bad output is caught."""
    def bench(n):
        return b"i" + str(n).encode() + b"e"

    def s(x):
        return str(len(x)).encode() + b":" + x

    info = b"d" + s(b"length") + bench(5) + s(b"name") + s(b"a") + s(b"piece length") + bench(1) + s(b"pieces") + s(b"") + b"e"
    good = b"d" + s(b"announce") + s(b"https://t.example/announce") + s(b"info") + info + b"e"
    with_date = b"d" + s(b"announce") + s(b"https://t.example/announce") + s(b"creation date") + bench(1) + s(b"info") + info + b"e"
    with_pass = b"d" + s(b"announce") + s(b"https://t.example/announce?passkey=X") + s(b"info") + info + b"e"
    bad_info = b"d" + s(b"announce") + s(b"https://t.example/announce") + s(b"info") + info.replace(b"a", b"b", 1) + b"e"
    trailing = good + b"junk"
    cases = {
        "creation date left in": (good, with_date),
        "passkey left in": (good, with_pass),
        "info bytes changed": (good, bad_info),
        "bytes after the end": (good, trailing),
    }
    if check_output(good, good):
        print("FAIL selftest: a clean torrent was reported as problems: %s" % check_output(good, good))
        return 1
    bad = 0
    for name, (orig, out) in cases.items():
        if not check_output(orig, out):
            print("FAIL selftest: %s was not caught" % name)
            bad += 1
    if bad == 0:
        print("PASS selftest: torrent gate catches 4 bad outputs and passes a clean one")
    return 1 if bad else 0


if __name__ == "__main__":
    if sys.argv[1:] == ["--selftest"]:
        sys.exit(selftest())
    sys.exit(main(sys.argv[1:]))
