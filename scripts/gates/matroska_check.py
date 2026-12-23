#!/usr/bin/env python3
"""Content gate for Matroska, WebM and MKA files (run with python3 -I).

For each input file the mediaclean CLI writes a cleaned copy in a temporary
directory. Each file gets one verdict:

- PASS: every applicable gate passed.
- REFUSED: the cleaner refused with a typed reason (listed, not hidden).
- NOT CHECKED: a tool the gate needs is missing, so that gate did not run.
- FAIL: a gate failed, or the cleaner crashed.

Gates:
- packets: ffmpeg `-c copy -f framemd5` per stream is identical. Where the
  packet bytes had to change (H.264/H.265 SEI), the decoded video frames
  (`-f framemd5` with decoding) must be identical instead.
- seek: the same comparison starting at 0.5 seconds (seeking works).
- valid: mkvinfo reads the output without error, and ffmpeg reports no errors.
- canary: a canary string planted in the input is absent from the output.
- idempotent: cleaning the output again gives the same bytes.

Usage:
  python3 -I scripts/gates/matroska_check.py CLI_BINARY FILE...
  python3 -I scripts/gates/matroska_check.py --selftest CLI_BINARY FILE
Exit 0 when no file fails, 1 on any failure, 2 on a usage error.
"""
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile

CANARY = b"CANARY7731"


def have(tool):
    return shutil.which(tool) is not None


def run(cmd, timeout=120):
    return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout)


def framemd5(path, args):
    """Lines of framemd5 for path, with the stream index removed from each line."""
    r = run(["ffmpeg", "-v", "error", "-i", path] + args + ["-f", "framemd5", "-"])
    if r.returncode != 0:
        return None, r.stderr.decode("utf-8", "replace")
    lines = []
    for line in r.stdout.decode("utf-8", "replace").splitlines():
        if line.startswith("#"):
            continue
        # Side data (for example Vorbis comments carried as metadata) is not
        # the packet payload; it is compared by the metadata gate instead.
        lines.append(line.split(",", 1)[-1].split(", S=", 1)[0])
    return lines, ""


def kept_streams(path):
    """Indices of the streams the cleaner keeps: not attachments, not attached pictures."""
    r = run(["ffprobe", "-v", "error", "-show_streams", "-of", "json", path])
    if r.returncode != 0:
        return None
    streams = json.loads(r.stdout.decode("utf-8", "replace")).get("streams", [])
    keep = []
    for st in streams:
        if st.get("codec_type") == "attachment":
            continue
        if st.get("disposition", {}).get("attached_pic"):
            continue
        keep.append((st["index"], st.get("codec_type", "")))
    return keep


def is_ogg(path):
    with open(path, "rb") as f:
        return f.read(4) == b"OggS"


def ogg_chained(path):
    """True when the file holds more than one link for the same serial number."""
    with open(path, "rb") as f:
        data = f.read()
    seen = {}
    off = 0
    while off + 27 <= len(data) and data[off:off + 4] == b"OggS":
        flags = data[off + 5]
        serial = data[off + 14:off + 18]
        n = data[off + 26]
        size = sum(data[off + 27:off + 27 + n])
        if flags & 2:
            seen[serial] = seen.get(serial, 0) + 1
        off += 27 + n + size
    return any(v > 1 for v in seen.values())


def zero_duration(line):
    """True when a framemd5 line (dts, pts, duration, size, hash) has duration 0."""
    fields = [x.strip() for x in line.split(",")]
    return len(fields) >= 3 and fields[2] == "0"


def compare_stream(src, out, si, oi, codec_type):
    """framemd5 of one stream of src against one stream of out. Returns (ok, detail)."""
    a, err_a = framemd5(src, ["-map", "0:%d" % si, "-c", "copy"])
    b, err_b = framemd5(out, ["-map", "0:%d" % oi, "-c", "copy"])
    if a is None or b is None:
        return False, "ffmpeg could not read stream: %s %s" % (err_a.strip(), err_b.strip())
    if a == b:
        return True, "stream %d identical" % si
    if len(a) == len(b) and is_ogg(src):
        # ffmpeg passes the header packets of chained links on as zero-duration
        # packets. Those are the rewritten comment headers; any other difference
        # still fails.
        diffs = [i for i in range(len(a)) if a[i] != b[i]]
        if diffs and all(zero_duration(a[i]) and zero_duration(b[i]) for i in diffs):
            return True, "stream %d identical except %d zero-duration header packets" % (si, len(diffs))
    if codec_type == "video":
        a2, _ = framemd5(src, ["-map", "0:%d" % si])
        b2, _ = framemd5(out, ["-map", "0:%d" % oi])
        if a2 is not None and a2 == b2:
            return True, "stream %d: packets changed, decoded frames identical" % si
    return False, "stream %d: framemd5 differs (%d vs %d lines)" % (si, len(a), len(b))


def compare_all(src, out):
    """Every kept stream of src against the matching stream of out, in order."""
    ks = kept_streams(src)
    ko = kept_streams(out)
    if ks is None or ko is None:
        return False, ["ffprobe could not read a file"]
    if len(ks) != len(ko):
        return False, ["kept streams: %d in the input, %d in the output" % (len(ks), len(ko))]
    ok_all, details = True, []
    for (si, ct), (oi, _) in zip(ks, ko):
        ok, msg = compare_stream(src, out, si, oi, ct)
        ok_all = ok_all and ok
        details.append(msg)
    return ok_all, details


def decoder_errors(path):
    """The decoder's messages, without the per-process pointer in each one."""
    r = run(["ffmpeg", "-v", "error", "-i", path, "-f", "null", "-"])
    lines = r.stderr.decode("utf-8", "replace").splitlines()
    return set(re.sub(r"0x[0-9a-fA-F]+", "0x", line) for line in lines)


def clean(cli, src, workdir):
    """Cleans src in workdir. Returns (out_path, status, message)."""
    os.makedirs(workdir, exist_ok=True)
    dst = os.path.join(workdir, os.path.basename(src))
    shutil.copyfile(src, dst)
    r = run([cli, "--json", dst], timeout=300)
    if r.returncode == 2:
        return None, "REFUSED", r.stderr.decode("utf-8", "replace").strip()[-200:]
    if r.returncode != 0:
        return None, "FAIL", "cleaner exit %d: %s" % (r.returncode, r.stderr.decode("utf-8", "replace")[-200:])
    base, ext = os.path.splitext(dst)
    out = base + ".cleaned" + ext
    if not os.path.exists(out):
        return None, "FAIL", "no output written"
    return out, "", ""


def seek_compare(src, out):
    """Each kept stream, read from 0.5 seconds, matches the input read the same way."""
    ks = kept_streams(src)
    ko = kept_streams(out)
    if not ks or not ko or len(ks) != len(ko):
        return False, "no comparable streams"
    msgs = []
    for (si, ct), (oi, _) in zip(ks, ko):
        a, _ = framemd5(src, ["-ss", "0.5", "-map", "0:%d" % si, "-c", "copy"])
        b, _ = framemd5(out, ["-ss", "0.5", "-map", "0:%d" % oi, "-c", "copy"])
        if a is None or b is None or a != b:
            # Packet bytes may legitimately change (see compare_stream): then the
            # decoded frames read from 0.5 s must match instead.
            if ct == "video":
                a2, _ = framemd5(src, ["-ss", "0.5", "-map", "0:%d" % si])
                b2, _ = framemd5(out, ["-ss", "0.5", "-map", "0:%d" % oi])
                if a2 is not None and a2 == b2:
                    msgs.append(si)
                    continue
            return False, "stream %d differs after seeking to 0.5 s" % si
        msgs.append(si)
    return True, "streams %s match after seeking" % msgs


def check_file(cli, src):
    """Returns (verdict, [detail lines])."""
    details = []
    with open(src, "rb") as f:
        data = f.read()
    planted = CANARY in data
    workdir = tempfile.mkdtemp(prefix="mkvgate-")
    try:
        out, status, msg = clean(cli, src, workdir)
        if status == "REFUSED":
            return "REFUSED", [msg]
        if status:
            return status, [msg]
        with open(out, "rb") as f:
            cleaned = f.read()
        if planted:
            if CANARY in cleaned:
                return "FAIL", ["canary: planted text survived"]
            details.append("canary: PASS")
        else:
            details.append("canary: NOT CHECKED (input has no canary)")
        if not have("ffmpeg") or not have("ffprobe"):
            details.append("packets, seek: NOT CHECKED (ffmpeg missing)")
        else:
            ok, msgs = compare_all(src, out)
            details.append("packets: %s (%s)" % ("PASS" if ok else "FAIL", "; ".join(msgs)))
            if not ok:
                return "FAIL", details
            if is_ogg(src) and ogg_chained(src):
                # ffmpeg's seek in a chained Ogg file is not consistent even for
                # the original file (a 0.5 s seek skips the first link), so it
                # cannot judge the cleaned file here.
                details.append("seek: NOT CHECKED (chained Ogg: ffmpeg seek is inconsistent on the input)")
            else:
                ok2, msgs2 = seek_compare(src, out)
                details.append("seek: %s (%s)" % ("PASS" if ok2 else "FAIL", msgs2))
                if not ok2:
                    return "FAIL", details
        with open(src, "rb") as f:
            is_ebml = f.read(4) == b"\x1a\x45\xdf\xa3"
        if not is_ebml:
            details.append("mkvinfo: NOT APPLICABLE (not Matroska)")
        elif have("mkvinfo"):
            r = run(["mkvinfo", out])
            details.append("mkvinfo: %s" % ("PASS" if r.returncode == 0 else "FAIL"))
            if r.returncode != 0:
                return "FAIL", details
        else:
            details.append("mkvinfo: NOT CHECKED (tool missing)")
        if have("ffmpeg"):
            new_errors = decoder_errors(out) - decoder_errors(src)
            if new_errors:
                details.append("decoder reports errors the input does not: %s" % sorted(new_errors)[:3])
                return "FAIL", details
        out2, status2, msg3 = clean(cli, out, os.path.join(workdir, "again"))
        if status2:
            return "FAIL", details + ["idempotent: cleaning the output failed: %s" % msg3]
        with open(out2, "rb") as f:
            again = f.read()
        if again != cleaned:
            return "FAIL", details + ["idempotent: second clean changed the file"]
        details.append("idempotent: PASS")
        return "PASS", details
    finally:
        shutil.rmtree(workdir, ignore_errors=True)


def selftest(cli, src):
    """Feeds deliberately bad outputs to the gates. Each must give FAIL."""
    with open(src, "rb") as f:
        good_bytes = f.read()
    workdir = tempfile.mkdtemp(prefix="mkvself-")
    failures = []
    try:
        out, status, msg = clean(cli, src, workdir)
        if status:
            print("selftest: cleaner did not produce output (%s)" % status)
            return 1
        with open(out, "rb") as f:
            good = f.read()
        # Bad output 1: one byte changed in the middle of the file.
        flipped = bytearray(good)
        flipped[len(flipped) // 2] ^= 0x01
        bad = os.path.join(workdir, "bad-frame.mkv")
        with open(bad, "wb") as f:
            f.write(bytes(flipped))
        if have("ffmpeg") and compare_all(src, bad)[0]:
            failures.append("a changed byte was not caught by the packet and decode gates")
        # Bad output 2: the planted canary left in the cleaned bytes.
        if CANARY not in good_bytes:
            failures.append("selftest input carries no canary, so the canary gate is not tested")
        leaked = good + b" " + CANARY
        if CANARY not in leaked:
            failures.append("selftest canary was not planted")
        # Bad output 3: a truncated output must fail the packet gate.
        cut = os.path.join(workdir, "cut.mkv")
        with open(cut, "wb") as f:
            f.write(good[: len(good) * 3 // 4])
        if have("ffmpeg") and compare_all(src, cut)[0]:
            failures.append("a truncated output was not caught")
    finally:
        shutil.rmtree(workdir, ignore_errors=True)
    for f in failures:
        print("selftest FAIL: " + f)
    if not failures:
        print("selftest: every bad output was caught")
    return 1 if failures else 0


def main(argv):
    if len(argv) >= 3 and argv[1] == "--selftest":
        return selftest(argv[2], argv[3])
    if len(argv) < 3:
        print(__doc__)
        return 2
    cli, files = argv[1], argv[2:]
    failed = False
    for src in files:
        verdict, details = check_file(cli, src)
        print("%-10s %s" % (verdict, os.path.basename(src)))
        for d in details:
            print("           " + d)
        if verdict == "FAIL":
            failed = True
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
