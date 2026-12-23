#!/usr/bin/env python3
"""Generated files with a canary planted in every place each format can hold text.

Every file is GENERATED here (ffmpeg, exiftool, Pillow or a template), never a
real file. The canary CANARY7731 is written into each metadata field the tool can
write. Each cleaned output must then hold no canary, raw or inside any zlib or gzip
stream, and no encoder name unless its report lists encoder text as Kept.

Usage: python3 -I scripts/gates/planted.py CLI_BINARY
Exit 0 when every generated file passes (or its tools are missing: NOT CHECKED),
1 on any failure, 2 on a usage error.
"""
import gzip
import json
import os
import shutil
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
GATES = os.path.join(HERE, "gates.py")
sys.path.insert(0, HERE)
import gates  # noqa: E402  (the same inflate helper the canary gate uses)

CANARY = "CANARY7731"
TEXT = CANARY + " planted"

# Fields planted into media files. ffmpeg maps each key to its container's tag.
FFMPEG_FIELDS = ["title", "artist", "album_artist", "album", "comment", "description",
                 "copyright", "author", "composer", "genre", "encoder", "lyrics",
                 "grouping", "language", "location"]


def have(tool):
    return shutil.which(tool) is not None


def run(cmd, cwd):
    return subprocess.run(cmd, cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=300)


def ffmpeg_media(d, name, args, meta_fields=True, chapters=False):
    """Writes name with ffmpeg; every FFMPEG_FIELDS key is set to TEXT."""
    out = os.path.join(d, name)
    cmd = ["ffmpeg", "-v", "error", "-y"]
    maps = []
    if chapters:
        ch = os.path.join(d, name + ".ffmeta")
        with open(ch, "w") as f:
            f.write(";FFMETADATA1\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=500\ntitle=%s chapter\n" % TEXT)
        # The chapter file is input 0. Its chapters and metadata go to the output
        # (output options come after every input).
        cmd += ["-i", ch]
        maps = ["-map_metadata", "0", "-map_chapters", "0"]
    cmd += args + maps
    if meta_fields:
        for k in FFMPEG_FIELDS:
            cmd += ["-metadata", "%s=%s" % (k, TEXT)]
    cmd.append(out)
    r = run(cmd, d)
    return out if r.returncode == 0 and os.path.exists(out) else None


def gen_mp4(d):
    src = ["-f", "lavfi", "-i", "testsrc=d=1:s=64x64:r=10", "-f", "lavfi", "-i", "sine=d=1"]
    return {
        "mp4": ffmpeg_media(d, "planted.mp4", src + ["-c:v", "libx264", "-c:a", "aac", "-shortest"],
                            chapters=True),
        "mov": ffmpeg_media(d, "planted.mov", src + ["-c:v", "libx264", "-c:a", "aac", "-shortest",
                            "-f", "mov"], chapters=True),
        "m4a": ffmpeg_media(d, "planted.m4a", ["-f", "lavfi", "-i", "sine=d=1", "-c:a", "aac", "-vn"]),
        # Other MP4-family extensions the cleaner accepts.
        "m4v": ffmpeg_media(d, "planted.m4v", src + ["-c:v", "libx264", "-c:a", "aac", "-shortest",
                            "-f", "mp4"]),
        "m4b": ffmpeg_media(d, "planted.m4b", ["-f", "lavfi", "-i", "sine=d=1", "-c:a", "aac", "-vn",
                            "-f", "ipod"]),
        # Fragmented (DASH-style moof and mdat pairs): the planted metadata is in the
        # moov, and the SEI text is in the fragment samples.
        "frag-mp4": ffmpeg_media(d, "planted-frag.mp4", src + ["-c:v", "libx264", "-c:a", "aac",
                                 "-shortest", "-movflags", "frag_keyframe+empty_moov+default_base_moof"]),
    }


def gen_pnm(d):
    """PNM with the canary in a header comment (the header is the only text place)."""
    px = bytes([90, 120, 150]) * (32 * 32)
    out = {}
    path = os.path.join(d, "planted.ppm")
    with open(path, "wb") as f:
        f.write(b"P6\n# " + TEXT.encode() + b"\n32 32\n255\n" + px)
    out["ppm"] = path
    pbm = os.path.join(d, "planted.pbm")
    with open(pbm, "wb") as f:
        f.write(b"P1\n# " + TEXT.encode() + b"\n8 2\n01010101\n10101010\n")
    out["pbm"] = pbm
    return out


def gen_audio(d):
    src = ["-f", "lavfi", "-i", "sine=d=1"]
    return {
        "mp3": ffmpeg_media(d, "planted.mp3", src + ["-c:a", "libmp3lame"]),
        "flac": ffmpeg_media(d, "planted.flac", src + ["-c:a", "flac"]),
        "wav": ffmpeg_media(d, "planted.wav", src + ["-c:a", "pcm_s16le"]),
    }


def exiftool_write(path, tags):
    """Writes tags into path with exiftool. Returns the path when it succeeded."""
    cmd = ["exiftool", "-overwrite_original", "-q"] + ["-%s=%s" % (k, TEXT) for k in tags] + [path]
    r = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120)
    return path if r.returncode == 0 else None


EXIF_TAGS = ["Artist", "Copyright", "ImageDescription", "UserComment", "XPAuthor", "XPComment",
             "XPTitle", "XPSubject", "XPKeywords", "Make", "Model", "Software", "OwnerName",
             "SerialNumber", "Creator", "Comment", "HostComputer",
             "XMP-dc:Creator", "XMP-dc:Title", "XMP-dc:Description", "XMP-dc:Rights",
             "XMP-photoshop:Headline", "XMP-xmp:CreatorTool", "IPTC:By-line", "IPTC:Caption-Abstract",
             "IPTC:Keywords", "GPSLatitude", "GPSLatitudeRef", "GPSLongitude", "GPSLongitudeRef",
             "DateTimeOriginal"]


def gen_images(d):
    from PIL import Image
    from PIL.PngImagePlugin import PngInfo
    out = {}
    base = Image.new("RGB", (32, 32), (90, 120, 150))

    jpg = os.path.join(d, "planted.jpg")
    base.save(jpg, "JPEG", comment=TEXT.encode())
    out["jpeg"] = exiftool_write(jpg, EXIF_TAGS)

    png = os.path.join(d, "planted.png")
    info = PngInfo()
    for key in ["Title", "Author", "Description", "Comment", "Copyright", "Software", "Source"]:
        info.add_text(key, TEXT)
    info.add_text("Zipped", TEXT, zip=True)
    base.save(png, "PNG", pnginfo=info)
    out["png"] = exiftool_write(png, ["XMP-dc:Creator", "XMP-dc:Title", "XMP-dc:Description",
                                      "XMP-xmp:CreatorTool"])

    gif = os.path.join(d, "planted.gif")
    base.convert("P").save(gif, "GIF", comment=TEXT.encode())
    out["gif"] = exiftool_write(gif, ["XMP-dc:Creator", "XMP-dc:Title"])

    webp = os.path.join(d, "planted.webp")
    base.save(webp, "WEBP")
    out["webp"] = exiftool_write(webp, ["Artist", "Copyright", "ImageDescription", "XMP-dc:Creator",
                                        "XMP-dc:Title", "GPSLatitude", "GPSLatitudeRef"])
    return out


def gen_svg(d):
    """An SVG template with the canary in every place the cleaner must clean: title,
    description, metadata, comments, data-* and editor attributes, external hrefs,
    CSS imports, processing instructions, and a raster data: URI with text. The
    same file is written gzipped as SVGZ."""
    from PIL import Image
    from PIL.PngImagePlugin import PngInfo
    png = os.path.join(d, "embedded.png")
    info = PngInfo()
    info.add_text("Comment", TEXT)
    Image.new("RGB", (4, 4), (1, 2, 3)).save(png, "PNG", pnginfo=info)
    import base64
    with open(png, "rb") as f:
        uri = "data:image/png;base64," + base64.b64encode(f.read()).decode()
    svg = """<?xml version="1.0" encoding="UTF-8"?>
<?xml-stylesheet href="%(t)s.css" type="text/css"?>
<!-- %(t)s -->
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"
     xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape" width="8" height="8" data-author="%(c)s">
<title>%(t)s</title><desc>%(t)s</desc><metadata>%(t)s</metadata>
<g inkscape:label="%(t)s" onclick="x()"><image xlink:href="file:///home/%(c)s/a.png" width="2" height="2"/>
<image href="%(c)s/relative.png" width="2" height="2"/>
<image xlink:href="%(uri)s" width="4" height="4"/>
<rect width="2" height="2" fill="url(file:///%(c)s/p.svg#g)" style="fill:url(http://%(c)s.invalid/x)"/>
<a xlink:href="https://%(c)s.invalid/"><rect width="1" height="1"/></a></g>
<style>@import url(https://%(c)s.invalid/s.css); .a{fill:red}</style>
</svg>
""" % {"t": TEXT, "c": CANARY, "uri": uri}
    out = {}
    path = os.path.join(d, "planted.svg")
    with open(path, "w") as f:
        f.write(svg)
    out["svg"] = path
    gz = os.path.join(d, "planted.svgz")
    with gzip.open(gz, "wb") as f:
        f.write(svg.encode())
    out["svgz"] = gz
    return out


def id3v1_tag():
    """A 128-byte ID3v1 tag with the canary in the title and comment fields."""
    tag = bytearray(128)
    tag[0:3] = b"TAG"
    tag[3:33] = TEXT.encode()[:30].ljust(30, b" ")
    tag[63:93] = TEXT.encode()[:30].ljust(30, b" ")
    tag[127] = 255
    return bytes(tag)


def apev2_footer():
    """An APEv2 tag with one text item that holds the canary, footer only."""
    key = b"Title"
    value = TEXT.encode()
    item = (len(value).to_bytes(4, "little") + (0).to_bytes(4, "little") + key + b"\x00" + value)
    size = len(item) + 32  # items plus the footer; no header
    footer = (b"APETAGEX" + (2000).to_bytes(4, "little") + size.to_bytes(4, "little")
              + (1).to_bytes(4, "little") + (0).to_bytes(4, "little") + bytes(8))
    return item + footer


# Appended-data cases. Every generated format gets the raw tail (bytes after the
# last structure). MP3 and FLAC also get an ID3v1 tag and an APEv2 tag, because
# those are the tails their cleaners name. A cleaner that refuses the file is a
# REFUSED, never a pass that hides the canary.
RAW_TAIL = b"\n" + TEXT.encode() + b"\n"
TAILS = {
    "tail": RAW_TAIL,
    "id3v1": lambda: id3v1_tag(),
    "apev2": lambda: apev2_footer(),
}
TAIL_FORMATS = {"mp3": ("tail", "id3v1", "apev2"), "flac": ("tail", "id3v1", "apev2")}


def with_tails(files):
    """For each generated file, writes a copy with each tail appended. Returns the
    extra {label+tail: path} entries. The original file is not changed."""
    extra = {}
    for label, path in list(files.items()):
        if not path:
            continue
        names = TAIL_FORMATS.get(label, ("tail",))
        for name in names:
            data = TAILS[name]
            if callable(data):
                data = data()
            with open(path, "rb") as f:
                body = f.read()
            out = path + "." + name
            with open(out, "wb") as f:
                f.write(body + data)
            extra[label + "+" + name] = out
    return extra


def gen_zip(d):
    """A ZIP archive with the canary in the archive comment, a member comment, an
    extra field, and a PNG member that holds the canary in a text chunk. The PNG
    is generated with Pillow. Written with Python's zipfile (a different writer
    from the cleaner)."""
    import io
    import zipfile
    from PIL import Image
    from PIL.PngImagePlugin import PngInfo
    png = io.BytesIO()
    info = PngInfo()
    info.add_text("Comment", TEXT)
    Image.new("RGB", (4, 4), (9, 8, 7)).save(png, "PNG", pnginfo=info)
    path = os.path.join(d, "planted.zip")
    with zipfile.ZipFile(path, "w", compression=zipfile.ZIP_DEFLATED) as z:
        z.comment = TEXT.encode()
        note = zipfile.ZipInfo("note.txt")
        note.comment = TEXT.encode()
        note.extra = b"\x75\x78\x04\x00" + b"\x00\x00\x00\x00" + b"CANARY7731"[:0]
        z.writestr(note, "plain text member")
        pic = zipfile.ZipInfo("pic.png")
        pic.extra = b"CANARY7731 unknown extra"
        z.writestr(pic, png.getvalue())
    return {"zip": path}


# Each generator returns {format label: path or None}. None means the tool is missing
# or could not write the field: the file is NOT CHECKED, never a pass.
GENERATORS = [
    (gen_mp4, ["ffmpeg"]),
    (gen_audio, ["ffmpeg"]),
    (gen_images, ["exiftool"]),
    (gen_pnm, []),
    (gen_svg, []),
    (gen_zip, []),
]


def gate(*args):
    r = subprocess.run([sys.executable, "-I", GATES, *args], stdout=subprocess.PIPE,
                       stderr=subprocess.STDOUT, timeout=300)
    return r.returncode, r.stdout.decode("utf-8", "replace").strip().splitlines()[-1:]


def in_has_canary(path):
    with open(path, "rb") as f:
        data = f.read()
    return any(CANARY.encode() in view for view in gates._inflated_views(data))


def out_has_canary_gone_silently(rep, out):
    """True when the output has no canary and the report has no Removed finding at
    all. Values are named only when the cleaner can name them, so this checks that
    something was reported, not that the text itself was printed."""
    with open(out, "rb") as f:
        data = f.read()
    if any(CANARY.encode() in view for view in gates._inflated_views(data)):
        return False
    return not (rep.get("Removed") or [])


def clean(cli, src, d):
    # -include-values puts the removed text in the report, so completeness can be checked.
    r = subprocess.run([cli, "-json", "-include-values", src], stdout=subprocess.PIPE,
                       stderr=subprocess.PIPE, timeout=300, cwd=d)
    if r.returncode != 0:
        return r.returncode, None, r.stderr.decode().strip()
    rep = json.loads(r.stdout.decode())["report"]
    return 0, rep, ""


def main(argv):
    if len(argv) != 2:
        print(__doc__)
        return 2
    cli = argv[1]
    counts = {"PASS": 0, "REFUSED": 0, "NOT CHECKED": 0, "FAIL": 0}
    d = tempfile.mkdtemp(prefix="mc-planted-")
    try:
        files = {}
        for fn, tools in GENERATORS:
            missing = [t for t in tools if not have(t)]
            if missing:
                print("NOT CHECKED %s: missing tool %s" % (fn.__name__, ", ".join(missing)))
                counts["NOT CHECKED"] += 1
                continue
            files.update(fn(d))
        files.update(with_tails(files))
        for label, path in sorted(files.items()):
            if not path:
                print("NOT CHECKED %s (generated): the tool did not write the planted file" % label)
                counts["NOT CHECKED"] += 1
                continue
            work = tempfile.mkdtemp(dir=d)
            src = os.path.join(work, "in" + os.path.splitext(path)[1])
            shutil.copy(path, src)
            code, rep, err = clean(cli, src, work)
            if code == 2:
                counts["REFUSED"] += 1
                print("REFUSED     %s (generated): %s" % (label, err))
                continue
            if code != 0:
                counts["FAIL"] += 1
                print("FAIL        %s (generated): cleaner exit %d %s" % (label, code, err))
                continue
            out = os.path.splitext(src)[0] + ".cleaned" + os.path.splitext(src)[1]
            kept_encoder = any(f["Kind"] == "encoder_text" for f in (rep.get("Kept") or []))
            notes = []
            # Completeness: if the planted text was in the input and is gone from the
            # output, the report must name it as removed. A silent removal fails.
            silent = in_has_canary(src) and out_has_canary_gone_silently(rep, out)
            if silent:
                notes.append("completeness: planted text removed without a Removed finding")
            if src.endswith(".svg"):
                rc, last = gate("render", src, out)
                if rc == 1:
                    silent = True
                    notes.append("render: " + (last[0] if last else "failed"))
                elif rc == 2:
                    notes.append("render: NOT CHECKED (" + (last[0] if last else "no Chromium") + ")")
            rc, last = gate("canary", out, CANARY)
            verdict = "FAIL" if silent else "PASS"
            if rc != 0:
                verdict = "FAIL"
                notes.append("canary: " + (last[0] if last else "failed"))
            rc, last = gate("encoders", out, "allow" if kept_encoder else "strict")
            if rc == 1:
                verdict = "FAIL"
                notes.append("encoders: " + (last[0] if last else "failed"))
            if "+" in label and not silent:
                # An appended tail must be named: trailing data or a named tag.
                kinds = {f.get("Kind") for f in (rep.get("Removed") or [])}
                if not kinds & {"trailing_data", "tags", "unknown_block", "padding", "cover_art"}:
                    verdict = "FAIL"
                    notes.append("tail: appended bytes not reported as removed")
            counts[verdict] += 1
            print("%-11s %s (generated)%s" % (verdict, label, ("; " + "; ".join(notes)) if notes else ""))
    finally:
        shutil.rmtree(d, ignore_errors=True)
    print("planted: %(PASS)d pass, %(REFUSED)d refused, %(NOT CHECKED)d not checked, %(FAIL)d fail" % counts)
    return 1 if counts["FAIL"] else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
