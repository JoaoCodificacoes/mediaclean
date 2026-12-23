#!/usr/bin/env python3
"""Writes the JPEG XL fixtures that name a frame and an extra channel.

libjxl's own encoder writes the names (through its C API, loaded with ctypes), so
the fixtures are valid for djxl. The cleaner must refuse the two named files and
accept the plain one. Run from the repository root:

    python3 -I scripts/gates/jxl_named_fixtures.py clean/testdata/jxl

Needs libjxl installed (libjxl.so with JxlEncoderSetFrameName).
"""
import ctypes
import ctypes.util
import os
import sys


def load():
    path = ctypes.util.find_library("jxl")
    if path is None:
        raise SystemExit("libjxl is not installed")
    lib = ctypes.CDLL(path)
    p = ctypes.c_void_p
    lib.JxlEncoderCreate.restype = p
    lib.JxlEncoderCreate.argtypes = [p]
    lib.JxlEncoderFrameSettingsCreate.restype = p
    lib.JxlEncoderFrameSettingsCreate.argtypes = [p, p]
    lib.JxlEncoderSetFrameName.argtypes = [p, ctypes.c_char_p]
    lib.JxlEncoderSetFrameDistance.argtypes = [p, ctypes.c_float]
    lib.JxlEncoderSetExtraChannelName.argtypes = [p, ctypes.c_size_t, ctypes.c_char_p, ctypes.c_size_t]
    lib.JxlEncoderInitBasicInfo.argtypes = [p]
    lib.JxlEncoderSetBasicInfo.argtypes = [p, p]
    lib.JxlEncoderAddImageFrame.argtypes = [p, p, p, ctypes.c_size_t]
    lib.JxlEncoderCloseInput.argtypes = [p]
    lib.JxlEncoderProcessOutput.argtypes = [p, ctypes.POINTER(p), ctypes.POINTER(ctypes.c_size_t)]
    lib.JxlEncoderProcessOutput.restype = ctypes.c_int
    return lib


def encode(lib, path, w, h, channels, pixels, frame_name=None, ec_name=None):
    enc = lib.JxlEncoderCreate(None)
    info = ctypes.create_string_buffer(256)
    lib.JxlEncoderInitBasicInfo(info)
    extra = 1 if channels == 4 else 0
    # JxlBasicInfo field offsets: xsize 4, ysize 8, bits_per_sample 12,
    # num_color_channels 52, num_extra_channels 56, alpha_bits 60.
    for off, v in {4: w, 8: h, 12: 8, 52: 3, 56: extra, 60: 8 if extra else 0}.items():
        ctypes.c_uint32.from_buffer(info, off).value = v
    if lib.JxlEncoderSetBasicInfo(enc, info) != 0:
        raise SystemExit("SetBasicInfo failed")
    if ec_name is not None:
        raw = ec_name.encode()
        if lib.JxlEncoderSetExtraChannelName(enc, 0, raw, len(raw)) != 0:
            raise SystemExit("SetExtraChannelName failed")
    settings = lib.JxlEncoderFrameSettingsCreate(enc, None)
    lib.JxlEncoderSetFrameDistance(settings, ctypes.c_float(1.0))
    if frame_name is not None and lib.JxlEncoderSetFrameName(settings, frame_name.encode()) != 0:
        raise SystemExit("SetFrameName failed")
    fmt = ctypes.create_string_buffer(24)
    ctypes.c_uint32.from_buffer(fmt, 0).value = channels
    ctypes.c_uint32.from_buffer(fmt, 4).value = 2  # JXL_TYPE_UINT8
    ctypes.c_uint32.from_buffer(fmt, 8).value = 0  # native endianness
    buf = ctypes.create_string_buffer(bytes(pixels), len(pixels))
    if lib.JxlEncoderAddImageFrame(settings, fmt, buf, len(pixels)) != 0:
        raise SystemExit("AddImageFrame failed")
    lib.JxlEncoderCloseInput(enc)
    out = bytearray()
    chunk = ctypes.create_string_buffer(1 << 16)
    while True:
        nxt = ctypes.cast(chunk, ctypes.c_void_p)
        avail = ctypes.c_size_t(len(chunk))
        status = lib.JxlEncoderProcessOutput(enc, ctypes.byref(nxt), ctypes.byref(avail))
        out += bytes(chunk)[: len(chunk) - avail.value]
        if status == 0:
            break
        if status != 2:
            raise SystemExit("ProcessOutput failed with status %d" % status)
    with open(path, "wb") as f:
        f.write(out)


def main(outdir):
    lib = load()
    w, h = 40, 24
    rgb = bytes(v for y in range(h) for x in range(w)
                for v in ((x * 6) & 255, (y * 9) & 255, ((x * y) // 5) & 255))
    rgba = bytes(v for i in range(w * h)
                 for v in (rgb[3 * i:3 * i + 3] + bytes([((i % w) * 10) & 255])))
    encode(lib, os.path.join(outdir, "named_frame_enc.jxl"), w, h, 3, rgb, frame_name="CANARY-FRAME-7731")
    encode(lib, os.path.join(outdir, "named_extra_enc.jxl"), w, h, 4, rgba, ec_name="CANARY-EC-7731")
    encode(lib, os.path.join(outdir, "plain_enc.jxl"), w, h, 3, rgb)


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit(__doc__)
    main(sys.argv[1])
