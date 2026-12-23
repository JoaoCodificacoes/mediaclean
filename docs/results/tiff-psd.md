# TIFF and PSD/PSB results

Scope: TIFF (classic and BigTIFF, both byte orders) and PSD/PSB. Other families are not in this branch.

Real: files from public sources (psd-tools test suite; golang.org/x/image test data; exiftool test images).
Generated: made locally with Pillow and ImageMagick. Refused and not checked are counted separately from passes.

## Per-format table

| Format | Real pass | Real refused | Real not checked | Generated pass | Generated refused | Content gate |
|---|---|---|---|---|---|---|
| TIFF (classic, BigTIFF, all byte orders, tiled, stripped, multi-page, SubIFD, JPEG-in-TIFF) | 18 | 2 | 3 | 16 | 0 | tiff_pixels.py (ImageMagick, every page, 16-bit RGBA hash, page count and size); Go tests decode with golang.org/x/image/tiff for classic files; canary, tags and encoders gates |
| PSD and PSB | 675 | 1 | 0 | 0 | 0 | psd_layers.py (psd-tools composite with ICC, every layer's name, bounds, blend mode, opacity, visibility and pixels); exiftool tag comparison |

PSD and PSB: all 676 files are public test files from the psd-tools repository (several producers, not separated). No PSD was generated locally, so the generated column is empty.

## TIFF

Real TIFF files: 23 (x/image test data, exiftool test images). Generated: 16 (Pillow: raw, LZW, deflate, PackBits, Group 4, CMYK, 3-page, EXIF; ImageMagick: MSB, zip, LZW with comment, 16-bit, big-endian, pages, tiled 32x32, JPEG-in-TIFF).

Real refusals (1):
- `invalid-palette-ref.tiff`: malformed. A value runs past the end of the file.

`ExifTool.tif` (Canon-made, TIFF based) is now cleaned as a plain TIFF. The camera check is structural only: a file is refused as RAW when it has DNGVersion (50706) or a colour filter array (33421/33422), and the maker name alone does not refuse it. Its ImageDescription is removed. The per-format counts above were not rerun after this change.

Real not checked (3, cleaned but not verified): `0x0.tiff`, `0x1.tiff`, `1x0.tiff`. ImageMagick cannot read the sources (zero-size page or zero RowsPerStrip, deliberately malformed in the test data). The cleaner accepts them and keeps the zero-size page as it is.

Camera RAW refusals (checked with the final build; all refused with a reason, none cleaned as TIFF):
- `DNG.dng`: sensor (CFA) camera raw file (TIFF based).
- `CanonRaw.cr2`: Canon CR2.
- `Nikon.nef`: sensor (CFA) camera raw file (TIFF based).
- `Panasonic.rw2`: Panasonic RW2.
- `ExifTool.tif`: see above.

Passing real BigTIFF: `BigTIFF.btf` from exiftool (ImageMagick page gate PASS).

Large file: 104.5 MB uncompressed 8-bit gray, 11000 x 9500 (over 100 MP). Final build: 0.60 s, peak RSS 353 MB (about 3.4 times the file size). ImageMagick page gate PASS. Output is the same size as input.

Second pass: all 37 cleaned TIFF outputs clean to identical bytes, and the second report removes nothing. (The padding byte after odd-length values and strips is counted as structure; see commit 74c9079.)

Fuzz: `FuzzTIFF`, 60 s, PASS (about 586,000 executions, earlier build).

Mutations (scripts/gates/mutate.py): 10 TIFF entries were added. The full run over the 71 entries then in the file caught 70; the one survivor (unused bytes not reported) is now caught by `TestTIFFTrailingBytesReported`, checked by applying that mutation by hand. A full rerun was not done.

## PSD and PSB

Results (676 files):
- 652 cleaned. psd_layers.py: 652 same, 0 different, 0 not checked. Second pass: 652 of 652 remove nothing.
- 1 refused:
  - 1 truncated file: `group-divider-blend-mode.psd`. The merged image declares 4 channels of 100 x 100 raw bytes, but only 1606 bytes follow. Refused as malformed.

Linked files (lnk2, lnk3, lnkD, lnkE) with embedded data (kind liFD) are cleaned by the same PSD cleaner through a child job, so the depth and size limits apply. Their original file name, creator code, modification time, open-file and content descriptors are removed; their unique ID is kept. External and alias links are removed (which removes the path). No file in the 676-file corpus changed output with this change, so the path is covered by unit tests only (TestPSDLinkedFileCleaned).

Compressed merged image (compression 2 or 3): the end of the zlib stream is found by inflating it. Bytes after the stream are removed and reported (TestPSDZipMergedImageEndFound).

Image resource names: the header name of every resource is emptied. Saved paths (2000–2997) keep their name and the clipping path (2999) and alpha names (1006, 1045) are listed as kept user text. Fixed-size resources (1005 and others) must be exactly their length: extra bytes are removed and reported, and shorter ones are refused.

exiftool, before and after: writer and reader names are empty; XMP, IPTC, Exif, thumbnail, slices, URL list, document identifiers, history, the ICC copyright and device description are gone. The ICC profile itself is kept (picture-defining), with its text fields handled by the existing ICC scrub.

Mutations: 6 PSD entries added; all 6 caught by the PSD tests (run with `psd-mut.py`, which used the entries from mutate.py).

Fuzz: `FuzzPSD`, 60 s, PASS (652,460 executions). A seeded bit-flip sweep (1500 flips for PSD and for PSB) is also a unit test.

### Allow-list decisions found by the gates

- Image resource 1057 (version information): its version number and hasRealMergedData flag are kept. Removing the flag changed the composite (the file was rendered as RGB instead of RGBA by psd-tools), so only the writer and reader names are removed. An unparseable 1057 block is removed.
- Colour lookup (`clrL`) and vibrance (`vibA`) layer blocks are kept. The first version removed them, which changed 17 adjustment-layer files; the layer-pixel gate caught it.
- Zero padding after the layer and mask section is reported as trailing data (found in `cactus_top.psd`, which psd-tools reads).
- Document-level `OCIO` (colour management config) and `TlpD` blocks are removed. Print information resources (1011, 1013, 1016, 1082, 1083, 10000) are removed. The composite gate passed on all 652 files with these removed.

## Known limits

TIFF:
- Compressed strips: slack after the rows cannot be detected without decoding. Only uncompressed strip slack is cut.
- Zero-size pages (3 real files) are cleaned but not checked by any decoder here.
- Camera-made TIFF that is not a RAW file (for example `ExifTool.tif`, made by Canon) is refused: it may be over-refused.
- Junk before the TIFF header is refused. Old-style JPEG compression (6) is refused.
- BigTIFF is not checked by golang.org/x/image (classic only); it is checked by the ImageMagick page gate.
- Memory is about 3.4 times the file size. Input is capped by the default MaxInputBytes (256 MiB).
- A single zero byte after an odd-length value or strip is treated as structure, not as removed data.

PSD and PSB:
- Smart objects and placed layers (PlLd, SoLd, SoLE, CgEd) are kept only when the whole structure is checked (psd_smart.go): every descriptor key, nested or not, is on the allow-list of its parent; value types outside the list (reference, alias, path, raw data, class) refuse the file; every text value is a GUID; every float is finite; the placed-layer Pascal ID is a 36-character GUID and its header is validated. Refusals name the key or type. The IDs kept (placed-object IDs) are named in the report, because they match the embedded file. The linked file itself is cleaned. The 23 corpus files pass the picture gate (identical).
- Layer modify dates inside the 16-bit layer data (`Lr16` and `Lr32` payloads) are kept, because that payload is the picture data. exiftool reports them in 32 of 652 files.
- Layer names and text are kept, as the allow-list requires; the names are listed in the report, and their values only with IncludeValues.
- The composite reference is psd-tools. If psd-tools renders a file wrongly, the gate cannot tell.
- mat2 could not be used: in this environment it fails to import (pycairo), and libmat2 has no PSD parser.
- No PSD was generated locally; the corpus is one producer-mixed public test set.

## Not done

- Smart-object and placed-layer descriptors: a new key, value type or non-GUID text is refused, not kept, so a new Photoshop version needs its key added to the allow-list after review.
- Compressed TIFF strip and tile slack (LZW, Deflate, PackBits end detection with byte-count rewrite). Not started; the limit above stands.
- DNG and the other RAW formats (CR2, NEF, ARW, RW2, ORF, PEF, RAF, CR3). Not started. The structural check refuses DNG, CR2, NEF and RW2 as RAW; no RAW file has been cleaned, and no LibRaw proof has been done.
- Wiring psd_layers.py and tiff_pixels.py into the corpus runner; both run standalone.
- A full mutation-gate run after the last PSD additions (the PSD entries were run on their own).

## Reproduce

    cd <repository root>
    GOMAXPROCS=2 go test -count=1 ./clean
    GOMAXPROCS=2 go build -o mediaclean ./cmd/mediaclean
    ./mediaclean FILE.psd        # writes FILE.cleaned.psd next to it
    python3 -I scripts/gates/psd_layers.py FILE.psd FILE.cleaned.psd
    python3 -I scripts/gates/tiff_pixels.py FILE.tif FILE.cleaned.tif
    scripts/verify.sh quick
