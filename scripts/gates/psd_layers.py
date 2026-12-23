#!/usr/bin/env python3
"""Picture and layer gate for PSD and PSB files, with psd-tools as the reader.

Usage: python3 -I scripts/gates/psd_layers.py SOURCE OUTPUT

The composite image (with the ICC profile applied, as psd-tools does by
default), every layer's name, bounds, blend mode, opacity, visibility and pixels
must be the same in SOURCE and OUTPUT. Cleaning may change the metadata; it must
not change the picture or the layers.

Exit status: 0 identical, 1 different or unreadable output, 2 not checked (the
source cannot be read by psd-tools, or psd-tools is not installed).
"""
import hashlib
import sys


def digest(path):
    """Returns (composite hash, layer list) read through psd-tools."""
    from psd_tools import PSDImage
    psd = PSDImage.open(path)
    image = psd.composite() if psd.width and psd.height else None
    h = hashlib.sha256()
    if image is not None:
        h.update(image.mode.encode())
        h.update(image.tobytes())
    layers = []
    for layer in psd.descendants():
        pixels = None
        if layer.width and layer.height and layer.kind == "pixel":
            pixels = hashlib.sha256(layer.topil().tobytes()).hexdigest()
        layers.append((layer.name, tuple(layer.bbox), str(layer.blend_mode),
                       layer.opacity, layer.visible, layer.kind, pixels))
    return h.hexdigest(), layers


def main(argv):
    if len(argv) != 3:
        print(__doc__.strip(), file=sys.stderr)
        return 2
    try:
        import psd_tools  # noqa: F401
    except ImportError:
        print("not checked: psd-tools is not installed", file=sys.stderr)
        return 2
    try:
        src = digest(argv[1])
    except Exception as e:  # the source is not readable by the reader
        print("not checked: source unreadable (%s)" % type(e).__name__, file=sys.stderr)
        return 2
    try:
        out = digest(argv[2])
    except Exception as e:
        print("different: output unreadable (%s: %s)" % (type(e).__name__, e), file=sys.stderr)
        return 1
    if src[0] != out[0]:
        print("different: composite image", file=sys.stderr)
        return 1
    if src[1] != out[1]:
        print("different: layers (%d and %d)" % (len(src[1]), len(out[1])), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
