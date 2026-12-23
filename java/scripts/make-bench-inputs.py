#!/usr/bin/env python3
"""Makes the benchmark inputs: JPEG, PNG and GIF at about 1.5, 5 and 25 MB.

Each file carries one planted marker per metadata kind, so the benchmark can say
which kinds each cleaner leaves behind:

  PLANT-EXIF  Exif ImageDescription (JPEG and PNG)
  PLANT-XMP   XMP packet in an APP1 segment (JPEG)
  PLANT-IPTC  IPTC headline in an APP13 segment (JPEG)
  PLANT-COM   comment (JPEG COM segment, GIF comment extension)
  PLANT-TEXT  tEXt chunk (PNG)

The pictures are noise, which compresses poorly, so the sizes are close to the
targets. Needs Pillow. Usage:

  make-bench-inputs.py OUT_DIR
"""
import io
import os
import struct
import sys

from PIL import Image

TARGETS = {"1500k": 1_500_000, "5m": 5_000_000, "25m": 25_000_000}


def jpeg_segment(marker: int, body: bytes) -> bytes:
    return bytes([0xFF, marker]) + struct.pack(">H", len(body) + 2) + body


def inject_jpeg(data: bytes) -> bytes:
    """Puts XMP, IPTC and a comment right after the SOI marker."""
    xmp = (b'http://ns.adobe.com/xap/1.0/\x00'
           b'<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">'
           b'<rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:creator>PLANT-XMP</dc:creator>'
           b'</rdf:Description></rdf:RDF></x:xmpmeta>')
    # IPTC headline (record 2, dataset 105) inside one 8BIM resource 0x0404.
    headline = b"PLANT-IPTC"
    iptc = bytes([0x1C, 2, 105]) + struct.pack(">H", len(headline)) + headline
    if len(iptc) % 2:
        # Image resource data is padded to an even length after the length field.
        pad = b"\x00"
    else:
        pad = b""
    res = b"8BIM" + struct.pack(">H", 0x0404) + b"\x00\x00" + struct.pack(">I", len(iptc)) + iptc + pad
    app13 = jpeg_segment(0xED, b"Photoshop 3.0\x00" + res)
    app1 = jpeg_segment(0xE1, xmp)
    com = jpeg_segment(0xFE, b"PLANT-COM")
    assert data[:2] == b"\xff\xd8"
    return data[:2] + app1 + app13 + com + data[2:]


def gif_with_comment(data: bytes) -> bytes:
    """Adds a comment extension after the header (GIF89a)."""
    # The header and logical screen descriptor are 13 bytes, plus an optional
    # global colour table; PIL writes the comment itself when asked.
    return data


def encode(fmt: str, side: int) -> bytes:
    img = Image.effect_noise((side, side), 90).convert("RGB")
    buf = io.BytesIO()
    if fmt == "jpg":
        exif = Image.Exif()
        exif[0x010E] = "PLANT-EXIF"
        img.save(buf, "JPEG", quality=90, exif=exif.tobytes())
        return inject_jpeg(buf.getvalue())
    if fmt == "png":
        from PIL.PngImagePlugin import PngInfo
        info = PngInfo()
        info.add_text("Author", "PLANT-TEXT")
        exif = Image.Exif()
        exif[0x010E] = "PLANT-EXIF"
        img.save(buf, "PNG", pnginfo=info, exif=exif.tobytes(), compress_level=6)
        return buf.getvalue()
    if fmt == "gif":
        img.convert("P", palette=Image.ADAPTIVE, colors=256).save(buf, "GIF", comment=b"PLANT-COM")
        return buf.getvalue()
    raise ValueError(fmt)


def make(fmt: str, target: int) -> bytes:
    """Scales the side of a noise picture until its size is near the target.

    One small probe gives the bytes per pixel; two refinements correct it.
    """
    probe = encode(fmt, 1000)
    side = int((target / (len(probe) / (1000 * 1000))) ** 0.5)
    data = encode(fmt, side)
    for _ in range(2):
        side = int(side * (target / len(data)) ** 0.5)
        data = encode(fmt, side)
    return data


def main() -> int:
    out = sys.argv[1]
    os.makedirs(out, exist_ok=True)
    for fmt in ("jpg", "png", "gif"):
        for label, target in TARGETS.items():
            data = make(fmt, target)
            path = os.path.join(out, f"{fmt}-{label}.{fmt}")
            with open(path, "wb") as f:
                f.write(data)
            print(path, len(data))
    return 0


if __name__ == "__main__":
    sys.exit(main())
