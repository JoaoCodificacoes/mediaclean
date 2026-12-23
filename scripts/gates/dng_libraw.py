#!/usr/bin/env python3
"""Decode gate for camera raw files, with LibRaw (through rawpy) as the decoder.

Usage: python3 -I scripts/gates/dng_libraw.py SOURCE OUTPUT
(run with a Python that has rawpy and numpy installed)

Both files are decoded by LibRaw. The cleaned file must decode to the same
sensor values, black and white levels, colour matrices, white balance, raw
pattern and rendered output as the source. Make and Model are kept and are not
compared here; the gate checks what decides the picture.

Exit status: 0 identical, 1 different or unreadable output, 2 not checked (the
source does not decode with LibRaw, rawpy is missing, or LibRaw renders the
source differently on each run, so the rendered output cannot be compared).
"""
import hashlib
import sys

try:
    import numpy as np
    import rawpy
except ImportError as e:  # the gate needs both; without them nothing is checked
    print("not checked: %s" % e)
    sys.exit(2)


def digest(arr):
    """SHA-256 of an array's bytes and its shape."""
    a = np.ascontiguousarray(arr)
    return hashlib.sha256(repr(a.shape).encode() + a.tobytes()).hexdigest()


def facts(path):
    """Everything the picture depends on, as a dict of comparable values."""
    with rawpy.imread(path) as r:
        out = {
            "raw_visible": digest(r.raw_image_visible),
            "black_per_channel": tuple(r.black_level_per_channel),
            "white_level": r.white_level,
            "color_matrix": digest(np.asarray(r.color_matrix, dtype=np.float64)),
            "camera_wb": digest(np.asarray(r.camera_whitebalance, dtype=np.float64)),
            "daylight_wb": digest(np.asarray(r.daylight_whitebalance, dtype=np.float64)),
            "raw_pattern": digest(np.asarray(r.raw_pattern)),
            "rgb_xyz_matrix": digest(np.asarray(r.rgb_xyz_matrix, dtype=np.float64)),
            "rendered": digest(r.postprocess(use_camera_wb=True, no_auto_bright=True, output_bps=16)),
        }
        # Rendering must be repeatable before it can prove anything: a second
        # render of the same file is compared, and a difference is recorded.
        again = digest(r.postprocess(use_camera_wb=True, no_auto_bright=True, output_bps=16))
        out["rendered_stable"] = again == out["rendered"]
    return out


def main():
    if len(sys.argv) != 3:
        print(__doc__)
        return 2
    src, out = sys.argv[1], sys.argv[2]
    try:
        a = facts(src)
    except Exception as e:
        print("not checked: LibRaw cannot decode the source: %s" % e)
        return 2
    try:
        b = facts(out)
    except Exception as e:
        print("different: the cleaned file does not decode: %s" % e)
        return 1
    skip = {"rendered_stable"} if a["rendered_stable"] else {"rendered_stable", "rendered"}
    bad = [k for k in a if k not in skip and a[k] != b.get(k)]
    if bad:
        print("different: " + ", ".join(bad))
        return 1
    if not a["rendered_stable"]:
        print("not checked: LibRaw renders the source differently on each run, so the rendered output cannot be compared; the raw facts are the same")
        return 2
    print("same: %d facts, including the rendered output" % (len(a) - 1))
    return 0


if __name__ == "__main__":
    sys.exit(main())
