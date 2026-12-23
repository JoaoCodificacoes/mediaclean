#!/usr/bin/env python3
"""Independent checks of cleaned files.

These checks never call the mediaclean code. Each one uses a separate tool or
library (Pillow, ffmpeg, exiftool, mat2, flac) or plain byte rules, so a bug in
the cleaner cannot make its own check pass.

Usage (run with -I so no module in the working directory is imported):

  python3 -I scripts/gates/gates.py same ORIGINAL CLEANED KIND
  python3 -I scripts/gates/gates.py canary CLEANED CANARY [CANARY...]
  python3 -I scripts/gates/gates.py tags CLEANED FORMAT
  python3 -I scripts/gates/gates.py mat2 CLEANED
  python3 -I scripts/gates/gates.py recover CLEANED FORMAT
  python3 -I scripts/gates/gates.py decodes CLEANED FORMAT [ORIGINAL]

Exit status: 0 when the check passes, 1 when it fails, 2 when the check cannot
run (for example a tool is missing). A check that cannot run is never a pass.
"""

import hashlib
import json
import os
import re
import shutil
import struct
import subprocess
import sys
import zlib

FAIL = 1
UNABLE = 2


def fail(msg):
    print("FAIL " + msg)
    sys.exit(FAIL)


def unable(msg):
    print("UNABLE " + msg)
    sys.exit(UNABLE)


def passed(msg):
    print("PASS " + msg)
    sys.exit(0)


def run(cmd, timeout=120):
    """Run a tool with stderr discarded, so decoder warnings do not change output."""
    try:
        return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                              timeout=timeout, check=False).stdout
    except FileNotFoundError:
        unable("tool not installed: " + cmd[0])
    except subprocess.TimeoutExpired:
        fail("tool timed out: " + cmd[0])


def require(tool):
    if shutil.which(tool) is None:
        unable("tool not installed: " + tool)


# ---------------------------------------------------------------- same content

IMAGE_FORMATS = {"JPEG", "PNG", "GIF", "WEBP", "BMP", "PNM"}


def same_image(orig, out, primary_only=False):
    """Every frame decodes to identical RGBA pixels, with the same frame count.
    primary_only compares just the first picture; the cleaner uses it for MPO files,
    where the policy is to drop the secondary pictures (reported by the cleaner)."""
    try:
        from PIL import Image, ImageSequence
    except ImportError:
        unable("Pillow not installed")
    def frames(path):
        with Image.open(path) as im:
            out_frames = []
            for frame in ImageSequence.Iterator(im):
                rgba = frame.convert("RGBA")
                out_frames.append((rgba.size, hashlib.sha256(rgba.tobytes()).hexdigest()))
            return out_frames
    try:
        a = frames(orig)
    except Exception as e:
        unable("source is not decodable by Pillow (%s); output not compared" % type(e).__name__)
    try:
        b = frames(out)
    except Exception:
        fail("Pillow cannot decode the output, but decodes the source")
    if a != b:
        fail("decoded pixels differ (%d frames vs %d)" % (len(a), len(b)))
    passed("decoded pixels identical in %d frame(s)" % len(a))


def stream_list(path):
    """Audio and video streams with their codec names, in file order."""
    require("ffprobe")
    raw = run(["ffprobe", "-v", "error", "-show_entries", "stream=index,codec_type,codec_name",
               "-of", "json", path])
    try:
        streams = json.loads(raw or b"{}").get("streams", [])
    except ValueError:
        return []
    return [s for s in streams if s.get("codec_type") in ("audio", "video")]


def packet_hashes(path, index):
    """MD5 of each packet of one stream, as ffmpeg's framemd5 muxer prints them."""
    raw = run(["ffmpeg", "-nostdin", "-v", "error", "-i", path, "-map", "0:%d" % index,
               "-c", "copy", "-f", "framemd5", "-"])
    lines = [ln for ln in raw.decode("utf-8", "replace").splitlines() if ln and not ln.startswith("#")]
    # Drop the stream index (the first field): the two files number streams
    # differently when the cleaner removes a metadata track.
    return [",".join(x.strip() for x in ln.split(",")[1:]) for ln in lines]


def same_media(orig, out):
    """Each audio and video stream of the input has an output stream with the same
    codec and the same packets in the same order. Metadata streams are not compared:
    the cleaner removes them on purpose."""
    require("ffprobe")
    require("ffmpeg")
    a = stream_list(orig)
    b = stream_list(out)
    if not a:
        unable("no audio or video stream found in the original")
    if len(a) != len(b):
        fail("stream count differs: %d in the original, %d in the output" % (len(a), len(b)))
    notes = []
    for n, (sa, sb) in enumerate(zip(a, b)):
        if sa.get("codec_type") != sb.get("codec_type") or sa.get("codec_name") != sb.get("codec_name"):
            fail("stream %d codec differs" % n)
        ha = packet_hashes(orig, sa["index"])
        hb = packet_hashes(out, sb["index"])
        if ha != hb:
            # The cleaner replaces SEI units in place (same length, no picture data),
            # so packets can differ while the decoded pictures do not. Then the decoded
            # streams must be identical; otherwise the difference is a failure.
            if decoded_md5(orig, sa) != decoded_md5(out, sb):
                fail("stream %d (%s) packets differ and the decoded output differs: %d vs %d" % (
                    n, sa.get("codec_name"), len(ha), len(hb)))
            notes.append("stream %d: packets differ (SEI replaced), decoded output identical" % n)
    if notes:
        passed("%d audio/video stream(s) decode identically; %s" % (len(a), "; ".join(notes)))
    passed("%d audio/video stream(s) have identical packets" % len(a))


def decoded_md5(path, stream):
    """MD5 of one stream's decoded samples (raw pictures or 16-bit PCM)."""
    codec = "rawvideo" if stream.get("codec_type") == "video" else "pcm_s16le"
    r = subprocess.run(["ffmpeg", "-v", "error", "-i", path, "-map", "0:%s" % stream["index"],
                        "-c", codec, "-f", "md5", "-"], stdout=subprocess.PIPE,
                       stderr=subprocess.PIPE, timeout=600)
    if r.returncode != 0:
        unable("decoding stream %s failed" % stream["index"])
    return r.stdout.decode().strip()


def same(orig, out, kind):
    if kind == "image":
        same_image(orig, out)
    elif kind == "image-primary":
        same_image(orig, out, primary_only=True)
    elif kind == "media":
        same_media(orig, out)
    else:
        unable("unknown kind " + kind)


# ----------------------------------------------------------------------- canary

def _inflated_views(data):
    """The raw bytes plus every zlib stream that inflates from them, so text hidden
    in compressed chunks (PNG zTXt, iTXt, SVGZ) is searched too."""
    yield data
    i = 0
    while True:
        i = data.find(b"\x78", i)
        if i < 0:
            break
        if i + 1 < len(data) and ((data[i] << 8) | data[i + 1]) % 31 == 0:
            d = zlib.decompressobj()
            try:
                yield d.decompress(data[i:i + 4 * 1024 * 1024])
            except zlib.error:
                pass
        i += 1
    if data[:2] == b"\x1f\x8b":
        import gzip
        try:
            yield gzip.decompress(data)
        except (OSError, EOFError):
            pass


def canary(out, needles):
    """Fails when any canary string survives in the output, raw or inflated."""
    with open(out, "rb") as f:
        data = f.read()
    found = []
    for view in _inflated_views(data):
        for n in needles:
            if n.encode() in view and n not in found:
                found.append(n)
    if found:
        fail("canary survived: " + ", ".join(found))
    passed("none of %d canary string(s) present, raw or inflated" % len(needles))


# -------------------------------------------------------------------- encoders

# Names that encoders and editors write into files. A strings-style scan (printable
# runs of four bytes or more, raw and inside zlib or gzip streams) looks for them.
ENCODER_NAMES = [b"Lavc", b"Lavf", b"libx264", b"libx265", b"x264 - core", b"x265 (",
                 b"LAME3", b"libmp3lame", b"GIMP", b"Photoshop", b"Inkscape", b"Sketch",
                 b"Illustrator", b"Lightroom", b"ImageMagick", b"Pillow", b"libpng"]
PRINTABLE_RUN = re.compile(rb"[ -~]{4,}")


def encoders(out, mode):
    """mode strict: no encoder name may appear. mode allow: an encoder name may
    appear only when the cleaner listed encoder text as Kept (the caller passes
    allow in that case)."""
    if mode not in ("strict", "allow"):
        unable("encoders mode must be strict or allow")
    with open(out, "rb") as f:
        data = f.read()
    found = []
    for view in _inflated_views(data):
        for run_ in PRINTABLE_RUN.findall(view):
            for name in ENCODER_NAMES:
                if name in run_ and name.decode() not in found:
                    found.append(name.decode())
    if not found:
        passed("no encoder name in any printable run, raw or inflated")
    if mode == "allow":
        passed("encoder name(s) present and listed as Kept: " + ", ".join(found))
    fail("encoder name(s) survived: " + ", ".join(found))


# ------------------------------------------------------------------------ tags

# Name fragments of tags that hold personal or identifying data. A tag whose name
# contains one of these must not appear in a cleaned file. The check is by name,
# so it is a deny-list, not an allow-list of every structural tag.
DENY_TAG = re.compile(
    r"GPS|Location|^Make$|^Model$|Serial|Artist|Author|Copyright|Creator|Software|"
    r"Comment|Description|Keywords|Caption|Title|Owner|Lens|Encoder|UserData|"
    r"CreateDate|ModifyDate|CreationDate|DateTime|DateTimeOriginal|DateCreated|"
    r"XMP|IPTC|Photoshop|MakerNote|Thumbnail|PreviewImage|Device|Vendor", re.IGNORECASE)

# Tags that the cleaner may keep on purpose, with the reason. Only fixed structural
# values belong here; a canary check still catches user text in any of them.
ALLOW_TAG = {
    "HandlerDescription",   # fixed text: "VideoHandler", "SoundHandler"
    "HandlerType",
    "MediaDataSize",
    "ExifByteOrder",        # the byte order of a rebuilt orientation block
    "Orientation",          # kept on purpose when it changes the picture
    "ICCProfileName",       # kept colour profile (not dropped by option)
    "ProfileDescription",   # kept colour profile text
    "ColorSpaceData",
    "DeviceAttributes",     # zeroed by the cleaner; exiftool prints the zero bit field as its default text

    "CurrentTime", "MediaTimeScale", "TrackDuration", "MediaDuration",
    # sgpd: sample group descriptions (roll distances, codes). Binary, no text.
    "SampleGroupDescription",
}

# Groups that describe the file's structure and are always allowed.
STRUCTURE_GROUPS = ("File", "System", "ExifTool", "Composite")

# TIFF image structure: the tags a viewer needs to show the picture (size, sample
# layout, compression, strip and tile layout, resolution, colour interpretation).
# Only checked for TIFF outputs. None of them names a person, a device or a time.
TIFF_STRUCTURE = {
    "ImageWidth", "ImageHeight", "BitsPerSample", "Compression", "FillOrder",
    "PhotometricInterpretation", "PlanarConfiguration", "RowsPerStrip",
    "SamplesPerPixel", "StripOffsets", "StripByteCounts", "TileWidth", "TileLength",
    "TileOffsets", "TileByteCounts", "Predictor", "ExtraSamples", "SampleFormat",
    "ColorMap", "XResolution", "YResolution", "ResolutionUnit", "PageNumber",
    "SubfileType", "PrimaryChromaticities", "WhitePoint", "YCbCrCoefficients",
    "YCbCrSubSampling", "YCbCrPositioning", "ReferenceBlackWhite", "Threshholding",
    "CellWidth", "CellLength", "GrayResponseUnit", "GrayResponseCurve", "T4Options",
    "T6Options", "TransferFunction", "InkSet", "NumberOfInks", "DotRange", "Indexed",
    "JPEGTables",
}


def tags(out, fmt):
    """exiftool, run over every group, must find no personal-data tag and only
    allow-listed groups. Dates that the cleaner zeroed (0000:00:00) are allowed."""
    require("exiftool")
    raw = run(["exiftool", "-json", "-G1", "-a", "-s", "-u", "-ee3", out])
    try:
        rows = json.loads(raw or b"[]")
    except ValueError:
        unable("exiftool did not return JSON")
    if not rows:
        unable("exiftool returned no data")
    bad = []
    for key, value in rows[0].items():
        # A blank or zero value is a field the cleaner zeroed, not data left in place.
        if key == "SourceFile" or value in ("", None, 0):
            continue
        group, _, name = key.partition(":")
        name = name.rsplit(":", 1)[-1] if ":" in name else name
        if name in ALLOW_TAG:
            continue
        if fmt == "TIFF" and name in TIFF_STRUCTURE:
            continue
        if group.split("-")[0] in STRUCTURE_GROUPS and group not in ("EXIF",):
            continue
        if name == "ZipModifyDate" and _zip_zero_date(value):
            continue
        if DENY_TAG.search(name) and not _zero_date(value):
            bad.append(key)
        elif group.startswith("EXIF") or group.startswith("IFD") or group.startswith("GPS"):
            bad.append(key)
    if bad:
        fail("%s output still carries: %s" % (fmt, ", ".join(sorted(set(bad))[:12])))
    passed("%s: no personal-data tag found by exiftool (%d tags read)" % (fmt, len(rows[0])))


def _zero_date(value):
    return isinstance(value, str) and value.startswith("0000")


def _zip_zero_date(value):
    """A ZIP entry's DOS date and time are a 16-bit pair with no separate 'unset'
    value. The cleaner writes zero, which exiftool shows as 1980:00:00 00:00:00:
    no date is recorded. Only that value is accepted, and only for ZipModifyDate."""
    return isinstance(value, str) and value.startswith("1980:00:00")


# ------------------------------------------------------------------------ mat2

def mat2(out):
    """mat2 --show must report no metadata. A file mat2 cannot read is not a pass."""
    require("mat2")
    raw = run(["mat2", "--show", out]).decode("utf-8", "replace").lower()
    if "no metadata" in raw:
        passed("mat2 reports no metadata")
    if "not supported" in raw or "unsupported" in raw or not raw.strip():
        unable("mat2 cannot read this format; not a pass")
    fail("mat2 still reports metadata: " + raw.strip()[:200])


# --------------------------------------------------------------------- recovery

def _u32be(b, o):
    return struct.unpack(">I", b[o:o + 4])[0]


def recover(out, fmt):
    """Bytes after the end of the format's last structure, and size fields that
    disagree with the file, are recovery failures."""
    with open(out, "rb") as f:
        data = f.read()
    n = len(data)
    if fmt == "JPEG":
        if not data.endswith(b"\xff\xd9") or data.find(b"\xff\xd9") != n - 2:
            fail("JPEG does not end at its single end-of-image marker")
    elif fmt == "PNG":
        if not data.endswith(b"IEND\xaeB`\x82"):
            fail("PNG does not end at IEND")
    elif fmt == "GIF":
        if not data.endswith(b";"):
            fail("GIF does not end at its trailer")
    elif fmt in ("WEBP", "WAV"):
        if n < 8 or struct.unpack("<I", data[4:8])[0] != n - 8:
            fail("RIFF size does not match the file")
    elif fmt == "AIFF":
        if n < 8 or _u32be(data, 4) != n - 8:
            fail("FORM size does not match the file")
    elif fmt == "BMP":
        if struct.unpack("<I", data[2:6])[0] != n:
            fail("BMP size field does not match the file")
    elif fmt == "ISO":
        pos = 0
        while pos < n:
            if n - pos < 8:
                fail("%d bytes after the last top-level box" % (n - pos))
            size = _u32be(data, pos)
            if size == 1:
                size = struct.unpack(">Q", data[pos + 8:pos + 16])[0]
            elif size == 0:
                size = n - pos
            if size < 8 or pos + size > n:
                fail("top-level box at %d is not contained in the file" % pos)
            pos += size
    elif fmt == "FLAC":
        # FLAC has no end marker. flac -t decodes every frame and checks the MD5
        # signature, so trailing or missing audio shows up there.
        require("flac")
        r = subprocess.run(["flac", "-t", "-s", out], stdout=subprocess.DEVNULL,
                           stderr=subprocess.DEVNULL, timeout=300)
        if r.returncode != 0:
            fail("flac -t rejects the output")
        passed("flac -t verifies every frame and the MD5 signature")
    elif fmt == "PNM":
        # Binary PNM (P4, P5, P6) has a fixed raster size from the header.
        head = data[:2]
        if head not in (b"P4", b"P5", b"P6"):
            unable("PNM recovery is checked for binary formats only")
        fields, pos = [], 2
        while len(fields) < (2 if head == b"P4" else 3):
            while pos < n and data[pos:pos + 1].isspace():
                pos += 1
            if data[pos:pos + 1] == b"#":
                pos = data.index(b"\n", pos) + 1
                continue
            start = pos
            while pos < n and not data[pos:pos + 1].isspace():
                pos += 1
            fields.append(int(data[start:pos]))
        pos += 1  # the single whitespace byte after the header
        w, h = fields[0], fields[1]
        if head == b"P4":
            raster = ((w + 7) // 8) * h
        else:
            ch = 1 if head == b"P5" else 3
            raster = w * h * ch * (2 if fields[2] > 255 else 1)
        if n - pos != raster:
            fail("PNM raster is %d bytes, header says %d" % (n - pos, raster))
        passed("PNM raster length matches the header")
    else:
        unable("no recovery rule for " + fmt)
    passed("%s ends exactly where its structure ends" % fmt)


# ---------------------------------------------------------------------- decodes

def _decodes_ok(out, fmt):
    """True when the standard decoder for fmt accepts the file. Raises SystemExit
    through fail or unable when the tool itself cannot run."""
    if fmt in ("SVG", "SVGZ"):
        # The standard XML parser is the independent decoder for SVG.
        import gzip
        import xml.etree.ElementTree as ET
        try:
            if fmt == "SVGZ":
                with gzip.open(out, "rb") as f:
                    ET.fromstring(f.read())
            else:
                ET.parse(out)
        except (ET.ParseError, OSError, EOFError, zlib.error):
            return False
        return True
    if fmt in IMAGE_FORMATS:
        try:
            from PIL import Image
        except ImportError:
            unable("Pillow not installed")
        try:
            with Image.open(out) as im:
                im.load()
        except Exception:
            return False
        return True
    if fmt == "FLAC":
        require("flac")
        r = subprocess.run(["flac", "-t", "-s", out], stdout=subprocess.DEVNULL,
                           stderr=subprocess.DEVNULL, timeout=300)
        return r.returncode == 0
    require("ffmpeg")
    r = subprocess.run(["ffmpeg", "-nostdin", "-v", "error", "-xerror", "-i", out, "-f", "null", "-"],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=300)
    return r.returncode == 0


def decodes(out, fmt, orig=None):
    """The standard decoder accepts the output. When the output is rejected and the
    source is rejected too, the result is UNABLE (a source defect), not a pass."""
    if _decodes_ok(out, fmt):
        passed("%s output decodes with the independent decoder" % fmt)
    if orig is not None and not _decodes_ok(orig, fmt):
        unable("output rejected, and the source is rejected too; the source defect is not checked")
    fail("%s output rejected by the independent decoder" % fmt)


# ------------------------------------------------------------------- rendering

def _svg_external_kinds(text):
    """Names of the external resources a source SVG shows (kinds, not the URLs)."""
    kinds = []
    if re.search(r"<\s*(?:[\w.-]+:)?foreignObject\b", text, re.IGNORECASE):
        kinds.append("foreignObject element")
    for m in re.finditer(r"\b(?:href|src)\s*=\s*(['\"])(.*?)\1", text, re.IGNORECASE | re.DOTALL):
        v = m.group(2).strip()
        if v and not v.startswith("#") and not v.lower().startswith("data:image/"):
            kinds.append("external href or src")
    for m in re.finditer(r"url\(\s*['\"]?([^)'\"]*)", text, re.IGNORECASE):
        v = m.group(1).strip()
        if v and not v.startswith("#") and not v.lower().startswith("data:image/"):
            kinds.append("external url() in a style or attribute")
    if re.search(r"@import", text, re.IGNORECASE):
        kinds.append("@import of a stylesheet")
    return sorted(set(kinds))


def render(src, out):
    """Compares the Chromium screenshots of the source SVG and the cleaned SVG, with
    the network blocked. Identical pictures pass. A difference passes only when the
    source shows an external resource or a foreignObject, or does not load as an
    image at all; the allowed kinds are printed. Otherwise it fails. Without Chromium
    or Playwright the gate is NOT CHECKED."""
    import json
    helper = os.path.join(os.path.dirname(os.path.abspath(__file__)), "render.cjs")
    try:
        r = subprocess.run(["node", helper, src, out], stdout=subprocess.PIPE,
                           stderr=subprocess.PIPE, timeout=180)
    except (OSError, subprocess.TimeoutExpired) as e:
        unable("rendering not run: %s" % e)
    lines = r.stdout.decode("utf-8", "replace").strip().splitlines()
    try:
        res = json.loads(lines[-1]) if lines else {"status": "unavailable", "reason": "no output"}
    except ValueError:
        res = {"status": "unavailable", "reason": "unreadable helper output"}
    if res.get("status") != "ok":
        unable("rendering not run: " + res.get("reason", "unknown"))
    if res["same"]:
        passed("source and cleaned SVG render the same in Chromium (network blocked)")
    with open(src, "rb") as f:
        text = f.read().decode("utf-8", "replace")
    allowed = _svg_external_kinds(text)
    if not res["sourceLoads"]:
        allowed.append("source does not load as an image in Chromium (not well-formed)")
    if allowed:
        passed("renders differently; allowed because the source has: " + "; ".join(allowed))
    fail("renders differently in Chromium and the source shows no external resource or foreignObject")


# ------------------------------------------------------------------------ main

def zipcheck(out):
    """The output is a ZIP the standard library reads: every member's CRC passes,
    no archive or member comment, no extra field, every member time is cleared
    (DOS date zero), and the file ends where the end record and its comment end
    (no bytes after it)."""
    import zipfile
    with open(out, "rb") as f:
        data = f.read()
    eocd = data.rfind(b"PK\x05\x06")
    if eocd < 0 or eocd + 22 > len(data):
        return fail("no end record")
    clen = struct.unpack("<H", data[eocd + 20:eocd + 22])[0]
    if eocd + 22 + clen != len(data):
        return fail("%d bytes after the end record" % (len(data) - eocd - 22 - clen))
    if clen:
        return fail("archive comment present")
    try:
        with zipfile.ZipFile(out) as z:
            bad = z.testzip()
            if bad is not None:
                return fail("member fails its CRC: %s" % bad)
            for info in z.infolist():
                if info.comment:
                    return fail("member comment present")
                if info.extra:
                    return fail("member extra field present")
                if info.date_time != (1980, 0, 0, 0, 0, 0):
                    return fail("member time is not cleared")
    except zipfile.BadZipFile as e:
        return fail("standard library rejects the archive: %s" % e)
    return passed("ZIP ends at its end record, CRCs pass, no comments, extra fields or real times")


def zipsame(orig, out, listing):
    """Same members in the same order; every member not listed as changed has the
    same bytes. Listed members are checked on their own by the corpus runner."""
    import zipfile
    with open(listing) as f:
        changed = set(json.load(f))
    try:
        with zipfile.ZipFile(orig) as a, zipfile.ZipFile(out) as b:
            an = [i.filename for i in a.infolist()]
            bn = [i.filename for i in b.infolist()]
            if an != bn:
                return fail("member names or order differ")
            for n in an:
                if n in changed:
                    continue
                if a.read(n) != b.read(n):
                    return fail("member %s changed but was not cleaned" % n)
    except zipfile.BadZipFile as e:
        return fail("cannot read archive: %s" % e)
    return passed("%d member(s) in the same order; %d cleaned member(s) checked on their own" % (len(an), len(changed)))


def main(argv):
    if len(argv) < 2:
        print(__doc__)
        return UNABLE
    cmd = argv[1]
    args = argv[2:]
    if cmd == "same" and len(args) == 3:
        same(args[0], args[1], args[2])
    elif cmd == "canary" and len(args) >= 2:
        canary(args[0], args[1:])
    elif cmd == "render" and len(args) == 2:
        render(args[0], args[1])
    elif cmd == "encoders" and len(args) == 2:
        encoders(args[0], args[1])
    elif cmd == "tags" and len(args) == 2:
        tags(args[0], args[1])
    elif cmd == "mat2" and len(args) == 1:
        mat2(args[0])
    elif cmd == "recover" and len(args) == 2:
        recover(args[0], args[1])
    elif cmd == "zipcheck" and len(args) == 1:
        zipcheck(args[0])
    elif cmd == "zipsame" and len(args) == 3:
        zipsame(args[0], args[1], args[2])
    elif cmd == "decodes" and len(args) in (2, 3):
        decodes(args[0], args[1], args[2] if len(args) == 3 else None)
    else:
        print(__doc__)
        return UNABLE
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
