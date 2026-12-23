#!/usr/bin/env python3
"""Feeds deliberately bad outputs to each gate. Every bad output must fail.

Run with: python3 -I scripts/gates/selftest.py  (exit 0 only when every bad case fails
and the good case passes). Each case is built from a generated file, never from a
real corpus file, so the self-test runs offline.
"""

import os
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
GATES = os.path.join(HERE, "gates.py")
sys.path.insert(0, HERE)


def gate(*args):
    r = subprocess.run([sys.executable, "-I", GATES, *args],
                       stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=600)
    return r.returncode, r.stdout.decode("utf-8", "replace").strip()


def make_png(path, color):
    from PIL import Image
    Image.new("RGB", (16, 16), color).save(path, "PNG")


def make_jpeg_with_text(path, text):
    from PIL import Image
    img = Image.new("RGB", (16, 16), (10, 20, 30))
    img.save(path, "JPEG", comment=text.encode())


def expect(name, want, got):
    code, out = got
    ok = code == want
    print(("ok   " if ok else "BAD  ") + name + ": exit %d (want %d) %s" % (code, want, out.splitlines()[-1] if out else ""))
    return ok


def main():
    results = []
    with tempfile.TemporaryDirectory(prefix="mc-selftest-") as d:
        # Pixels: an identical copy passes; one changed pixel must fail.
        orig = os.path.join(d, "orig.png")
        same = os.path.join(d, "same.png")
        bad = os.path.join(d, "one_pixel.png")
        make_png(orig, (200, 100, 50))
        make_png(same, (200, 100, 50))
        from PIL import Image
        im = Image.open(orig).convert("RGB")
        im.putpixel((3, 4), (201, 100, 50))
        im.save(bad, "PNG")
        results.append(expect("same: identical PNG", 0, gate("same", orig, same, "image")))
        results.append(expect("same: one changed pixel", 1, gate("same", orig, bad, "image")))

        # Canary: text left in the output must fail; a clean output must pass.
        left = os.path.join(d, "left.jpg")
        clean = os.path.join(d, "clean.jpg")
        make_jpeg_with_text(left, "CANARY-AUTHOR-7731")
        make_jpeg_with_text(clean, "")
        results.append(expect("canary: text left in JPEG comment", 1,
                              gate("canary", left, "CANARY-AUTHOR-7731")))
        results.append(expect("canary: text absent", 0,
                              gate("canary", clean, "CANARY-AUTHOR-7731")))

        # Encoders: an encoder name in the output fails in strict mode; with encoder
        # text listed as Kept (allow mode) it passes; a clean output passes.
        enc = os.path.join(d, "enc.bin")
        with open(enc, "wb") as f:
            f.write(b"\x00\x01 Lavc60.31.102 libx264 \x00")
        results.append(expect("encoders: name present, strict", 1, gate("encoders", enc, "strict")))
        results.append(expect("encoders: name present, listed as Kept", 0, gate("encoders", enc, "allow")))
        results.append(expect("encoders: clean output", 0, gate("encoders", clean, "strict")))

        # Rendering: a recoloured drawing must fail; an identical one must pass.
        # Without Chromium or Playwright the rendering cases are skipped, not passed.
        red = os.path.join(d, "red.svg")
        blue = os.path.join(d, "blue.svg")
        same_svg = os.path.join(d, "same.svg")
        svg = '<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40">'
        with open(red, "w") as f:
            f.write(svg + '<rect width="40" height="40" fill="#ff0000"/></svg>')
        with open(blue, "w") as f:
            f.write(svg + '<rect width="40" height="40" fill="#0000ff"/></svg>')
        with open(same_svg, "w") as f:
            f.write(svg + '<rect width="40" height="40" fill="#ff0000"/></svg>')
        probe = gate("render", red, same_svg)
        if probe[0] == 2:
            print("skip render cases: " + (probe[1] or "rendering not available"))
        else:
            results.append(expect("render: identical SVG", 0, probe))
            results.append(expect("render: recoloured drawing", 1, gate("render", red, blue)))

        # Media: a WAV with a different tone must fail the same-media gate; a copy must pass.
        if subprocess.run(["ffmpeg", "-version"], stdout=subprocess.PIPE, stderr=subprocess.PIPE).returncode == 0:
            tone = os.path.join(d, "tone440.wav")
            other = os.path.join(d, "tone880.wav")
            copy = os.path.join(d, "copy.wav")
            for path, freq in ((tone, 440), (other, 880)):
                subprocess.run(["ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i",
                                "sine=frequency=%d:duration=1" % freq, path], check=True)
            subprocess.run(["ffmpeg", "-v", "error", "-y", "-i", tone, "-c", "copy", copy], check=True)
            results.append(expect("same media: identical copy", 0, gate("same", tone, copy, "media")))
            results.append(expect("same media: different audio", 1, gate("same", tone, other, "media")))
        else:
            print("skip same-media cases: ffmpeg not installed")

        # Recovery: bytes after the PNG IEND must fail; a clean PNG must pass.
        tail = os.path.join(d, "tail.png")
        with open(orig, "rb") as f, open(tail, "wb") as g:
            g.write(f.read() + b"HIDDEN-TAIL")
        results.append(expect("recover: bytes after IEND", 1, gate("recover", tail, "PNG")))
        results.append(expect("recover: clean PNG", 0, gate("recover", orig, "PNG")))

        # Decodes: a truncated PNG must fail the standard decoder check.
        trunc = os.path.join(d, "trunc.png")
        with open(orig, "rb") as f:
            data = f.read()
        with open(trunc, "wb") as g:
            g.write(data[: len(data) // 2])
        results.append(expect("decodes: truncated PNG", 1, gate("decodes", trunc, "PNG")))
        results.append(expect("decodes: valid PNG", 0, gate("decodes", orig, "PNG")))

    passed = sum(results)
    print("selftest: %d of %d cases behaved as required" % (passed, len(results)))
    return 0 if passed == len(results) else 1


if __name__ == "__main__":
    sys.exit(main())
