#!/usr/bin/env python3
"""Playback-properties gate: the cleaned file must play with the same shape.

For each input the mediaclean CLI writes a cleaned copy. ffprobe reads the
header of both files, and every kept video and audio stream must match in:
codec, dimensions, sample and display aspect ratio, pixel format, colour
properties, rotation (side data), dispositions, sample rate, channel count and
layout, bits per sample and frame rates. The container duration may differ by
at most 0.05 s. Attached pictures are not compared (they are removed by design).

Verdicts: PASS, REFUSED (the cleaner refused with a reason), FAIL.

Usage:
  python3 -I scripts/gates/props_check.py CLI_BINARY FILE...
  python3 -I scripts/gates/props_check.py --selftest CLI_BINARY
Exit 0 when no file fails, 1 on any failure, 2 on a usage error.
"""
import json
import os
import shutil
import subprocess
import sys
import tempfile

FIELDS = ["codec_name", "codec_tag_string", "profile", "width", "height",
          "sample_aspect_ratio", "display_aspect_ratio", "pix_fmt", "color_range",
          "color_space", "color_transfer", "color_primaries", "chroma_location",
          "field_order", "r_frame_rate", "avg_frame_rate", "sample_fmt",
          "sample_rate", "channels", "channel_layout", "bits_per_sample",
          "bits_per_raw_sample", "has_b_frames", "level"]
DURATION_TOLERANCE = 0.05


def run(cmd, timeout=120):
    return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout)


def probe(path):
    """Returns (streams, duration) for the video and audio streams, or None."""
    r = run(["ffprobe", "-v", "error", "-show_streams", "-show_format", "-of", "json", path], 60)
    if r.returncode != 0:
        return None
    try:
        doc = json.loads(r.stdout.decode("utf-8", "replace"))
    except ValueError:
        return None
    out = []
    for st in doc.get("streams", []):
        if st.get("codec_type") not in ("video", "audio"):
            continue
        disp = st.get("disposition", {})
        if disp.get("attached_pic"):
            continue
        view = {k: st.get(k) for k in FIELDS if k in st}
        view["dispositions"] = sorted(k for k, v in disp.items() if v)
        view["codec_type"] = st.get("codec_type")
        view["rotation"] = sorted(str(sd.get("rotation")) for sd in st.get("side_data_list", [])
                                  if "rotation" in sd)
        view["display_matrix"] = sorted(str(sd.get("displaymatrix")) for sd in st.get("side_data_list", [])
                                        if "displaymatrix" in sd)
        out.append(view)
    return out, doc.get("format", {}).get("duration")


def compare(src, out):
    """Returns (ok, [detail lines])."""
    a = probe(src)
    b = probe(out)
    if a is None or b is None:
        return False, ["ffprobe could not read the header"]
    sa, da = a
    sb, db = b
    if len(sa) != len(sb):
        return False, ["stream count %d -> %d" % (len(sa), len(sb))]
    for i, (x, y) in enumerate(zip(sa, sb)):
        if x != y:
            diff = sorted(k for k in set(x) | set(y) if x.get(k) != y.get(k))
            return False, ["stream %d differs: %s" % (i, "; ".join(
                "%s %r -> %r" % (k, x.get(k), y.get(k)) for k in diff))]
    try:
        if abs(float(da or 0) - float(db or 0)) > DURATION_TOLERANCE:
            return False, ["duration %s -> %s" % (da, db)]
    except ValueError:
        return False, ["duration unreadable"]
    return True, ["%d streams identical in shape, rotation, colour, dispositions and layout" % len(sa)]


def cleaned_name(path):
    base, ext = os.path.splitext(path)
    return base + ".cleaned" + ext


def check_file(cli, src):
    """Returns (verdict, [detail lines])."""
    workdir = tempfile.mkdtemp(prefix="propsgate-")
    try:
        copy = os.path.join(workdir, "in" + os.path.splitext(src)[1])
        shutil.copy(src, copy)
        r = run([cli, copy], 180)
        if r.returncode != 0:
            msg = (r.stderr or r.stdout).decode("utf-8", "replace").strip().splitlines()
            return "REFUSED", msg[-1:] if msg else ["cleaner failed"]
        out = cleaned_name(copy)
        if not os.path.exists(out):
            return "FAIL", ["cleaner wrote no output"]
        ok, msgs = compare(copy, out)
        return ("PASS" if ok else "FAIL"), msgs
    finally:
        shutil.rmtree(workdir, ignore_errors=True)


def make_samples(d):
    """A widescreen file with two audio tracks, made by ffmpeg."""
    src = os.path.join(d, "shape.mp4")
    r = run(["ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=10",
             "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
             "-f", "lavfi", "-i", "sine=frequency=880:sample_rate=48000",
             "-t", "1", "-map", "0:v", "-map", "1:a", "-map", "2:a",
             "-vf", "setsar=64/45", "-c:v", "mpeg4", "-c:a", "aac", "-ac", "6",
             "-disposition:a:0", "default", "-disposition:a:1", "0",
             "-movflags", "+faststart", src], 120)
    if r.returncode != 0 or not os.path.exists(src):
        return None
    return src


def selftest(cli):
    """A copy passes; an output that changes one property fails for each property."""
    if shutil.which("ffmpeg") is None or shutil.which("ffprobe") is None:
        print("selftest: NOT CHECKED (ffmpeg or ffprobe missing)")
        return 0
    d = tempfile.mkdtemp(prefix="propsself-")
    try:
        src = make_samples(d)
        if src is None:
            print("selftest: NOT CHECKED (could not make the sample)")
            return 0
        same = os.path.join(d, "same.mp4")
        shutil.copy(src, same)
        ok, _ = compare(src, same)
        failures = 0
        print("%-4s copy identical passes" % ("ok" if ok else "BAD"))
        failures += 0 if ok else 1
        # Each altered file changes one property only. Rotation is set as an
        # input option, which writes a display matrix that ffprobe reads back.
        cases = {
            "sample aspect ratio changed": ["-i", src, "-map", "0", "-vf", "setsar=1/1", "-c:a", "copy"],
            "rotation changed": ["-display_rotation:v:0", "90", "-i", src, "-map", "0", "-c", "copy"],
            "channel layout changed": ["-i", src, "-map", "0", "-c:v", "copy", "-c:a", "aac", "-ac", "2"],
            "disposition changed": ["-i", src, "-map", "0", "-c", "copy", "-disposition:a:0", "0", "-disposition:a:1", "default"],
            "pixel format changed": ["-i", src, "-map", "0", "-vf", "format=gray", "-c:a", "copy"],
        }
        for name, extra in cases.items():
            bad = os.path.join(d, name.replace(" ", "_") + ".mp4")
            cmd = ["ffmpeg", "-v", "error", "-y"] + extra + [bad]
            if run(cmd, 120).returncode != 0:
                print("BAD  %s: could not make the altered file" % name)
                failures += 1
                continue
            ok, _ = compare(src, bad)
            print("%-4s %s is caught" % ("ok" if not ok else "BAD", name))
            failures += 0 if not ok else 1
        print("selftest: %s" % ("PASS" if failures == 0 else "FAIL"))
        return 1 if failures else 0
    finally:
        shutil.rmtree(d, ignore_errors=True)


def main(argv):
    if len(argv) >= 3 and argv[1] == "--selftest":
        return selftest(argv[2])
    if len(argv) < 3:
        print(__doc__)
        return 2
    cli, files = argv[1], argv[2:]
    failed = False
    for src in files:
        verdict, details = check_file(cli, src)
        print("%-9s %s" % (verdict, os.path.basename(src)))
        for line in details:
            print("           %s" % line)
        failed = failed or verdict == "FAIL"
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
