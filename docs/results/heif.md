# HEIF, HEIC and AVIF cleaning: results

Branch `family/heif`. Code in `clean/heif*.go`, `clean/detect.go` (brands),
`clean/format.go` (dispatch). Gates: `clean/heif_test.go`, `clean/heif_build_test.go`,
`clean/fuzz_heif_test.go`, ten HEIF entries in `scripts/gates/mutate.py`,
and the pixel gate `scripts/gates/heif_pixels.py`.

## What is supported

| Format | Status |
|---|---|
| HEIC/HEIF still pictures (single items, `grid`, `iden`, `iovl`, `tmap`) | cleaned |
| AVIF still pictures (AV1 items, alpha, grid) | cleaned |
| HEIF image sequences (`moov` present) | refused, `ErrUnsupported` |
| Compact `mini` header (`mif3` major brand) | refused, `ErrUnsupported` |
| Uncompressed (`unci`) items | refused, `ErrUnsupported` |

Brands recognised: `avif`/`avis` → AVIF; `heic heix hevc heim heis hevm hevs mif1 mif2 mif3 msf1` → HEIC.

## Rebuilding, not copying

The cleaner does not copy the metadata boxes and cut them out. It rebuilds the
item graph: it parses `meta` (hdlr, pitm, iinf, iloc v0/v1/v2, iref, iprp/ipco/ipma,
idat, grpl, dinf), keeps only the items and properties on an allow-list, then
writes `meta` and `mdat` again with new offsets. Item data is copied byte for
byte from its extents (construction method 0 and 1). Method 2 and external data
references are refused.

Kept: the primary picture, derived items the primary needs (grid, iovl, tmap),
alpha auxiliary images, HDR gain map auxiliary images, `colr nclx`, `ispe`, `pixi`,
`clap`, `irot`/`imir`, and the codec configuration (`hvcC`, `av1C`).

Removed and reported:

- Exif (its orientation is not applied, see Orientation), XMP (`mime`), `jumb`/`uri ` (C2PA) items and properties, `thmb` thumbnails.
- Trailing bytes after the complete file (see Trailing bytes), including appended MP4 files and Samsung SEFT markers.
- `content_type` and `content_encoding` strings of items (removed with the item).
- Depth maps and matte/disparity auxiliary images (they describe more of the scene than the picture).
- ICC profiles (`prof`/`rICC`) are scrubbed of device fields, or dropped (see `DropColorProfile`).
- Unknown `meta` children, `udes`, and any property not on the allow-list.
- Filler, reserved and unspecified HEVC NAL units; HEVC SEI types other than the
  allow-list (`0, 1, 19, 132, 137, 144`), and types 4 and 5 except where
  `removableSEI` keeps HDR10+ or ATSC data.
- AV1 metadata OBUs other than types 1, 2, 3 (type 4 T.35 user data, 5 timecode, padding 15 removed).

## Orientation

In HEIF and AVIF, the item properties decide how a picture is displayed:
decoders apply `irot` and `imir` and ignore Exif orientation. Exif orientation
is informational. So the cleaner removes Exif and adds no transform. A picture
with no `irot`/`imir` keeps none; a picture with transforms keeps them
unchanged. Where a kept picture's `irot`/`imir` disagree with its Exif
orientation, the disagreement is reported under Removed (`KindOrientation`) and
the transforms stay.

Checked: `o6.heic` and `o6.avif` (Exif orientation 6, no transform) display as
320x200 with libheif, and their cleaned copies display 320x200 too. An earlier
version wrote Exif into irot/imir and turned those copies into 200x320; that
rotated pictures that were displayed correctly and was wrong.

`irot` is counter-clockwise quarter turns. `imir` axis 0 is top-to-bottom and
axis 1 is left-to-right, as checked with libheif 1.17 and avifenc.

## Primary item

The primary item (pitm) must be a picture item (hvc1, hev1, av01, grid, iden,
iovl, tmap), and must not be the source of a `thmb` or `auxl` reference. A
`thmb` reference runs from the thumbnail to the picture it shows, so a primary
that is a thumbnail would show the wrong picture. `invalid_id.heic` (pillow-heif
test images) is refused for this reason: `pitm` names item 2, a thumbnail of item 3.

## Trailing bytes

Phones append data after the last box. The complete file is `ftyp`, one
`meta`, and the boxes before the first one that does not parse. Bytes after that
point are dropped and reported as `trailing_data`, with a reason:

- an appended file (a second `ftyp`, for example a motion photo's MP4);
- a Samsung SEFT marker;
- other bytes.

A trailer is refused, not cut, if any extent of any item (construction method 0)
lies beyond the end of the complete file: the picture data would then be in
the trailing bytes. A broken `mdat` whose data is still inside the file is
refused for the same reason.

## Refusals and reasons

Counts are from the final corpus run (see Corpus, which lists all 107).

| Reason | Files |
|---|---|
| uncompressed primary (`unci`): uncompressed images are not supported | 85 |
| image sequences (`moov`) are not supported yet | 4 |
| compact HEIF header (`mini`) is not supported yet | 4 |
| no known signature (text files, an empty file, a TIFF) | 6 |
| extent lies in the trailing bytes (corrupted files; refused, not cut) | 2 |
| `AV1 OBU header runs past the item` (libheif malformed-test file) | 2 |
| primary item is a thumbnail of another item (`invalid_id.heic`) | 1 |
| `item N extent runs past its source` (libheif malformed-test file) | 1 |
| zero meta boxes (corrupted file) | 1 |
| HEVC NAL length past the data (truncated file) | 1 |

## Pixel gate

`scripts/gates/heif_pixels.py CLEANER FILE...`. The cleaner runs on a copy. The
source and the cleaned output are decoded with `heif-convert` (libheif), which
applies `irot`/`imir` and nothing else. Exif orientation is not applied to
either side: the cleaned file must display exactly as the source does. The
pixels of the two decodes must be equal, and the sizes must match.

Negative control: the old rotating output of `o6.heic` fails with
`FAIL size (320, 200) vs (200, 320)`. A mutation that writes Exif back as
irot/imir must be caught. Each file gets PASS,
FAIL, REFUSED (with the cleaner's message) or NOT CHECKED (the source does not
decode, so nothing is compared). A missing tool is never a pass.

Negative controls (run outside the repo): raw input as the
output fails; orientation 6 compared with orientation 1 fails; orientation 6
compared with orientation 8 fails.

## Corpus

Final run: 387 files, with `scripts/gates/heif_pixels.py` on the final binary
(commit 5a8839c), run under a Python that has pillow-heif. Results: 278 PASS,
107 REFUSED, 2 NOT CHECKED, 0 FAIL.

| Source | Files | PASS | REFUSED | NOT CHECKED | Licence note |
|---|---|---|---|---|---|
| AOM av1-avif test files (`https://github.com/AOMediaCodec/av1-avif/archive/refs/heads/master.tar.gz`, archive not kept) | 172 | 170 | 2 (image sequences) | 0 | Link-U and Apple: CC BY-SA 4.0 (their `LICENSE.txt`/`license.txt`). Netflix: its own licence text in the folder. Microsoft: `ReadMe.md`. |
| libheif tests/data and examples folder (`https://github.com/strukturag/libheif/archive/refs/heads/master.tar.gz`; archive SHA-256 `e73eca2500618e40b0eaf3253bfa5970de18743636e9569934ed6721386d53e3`, 2371680 bytes) | 104 | 9 | 93 | 2 | Not verified in this run for the test data. Test inputs only. |
| libheif `examples/example.heic` (718114 bytes) | 1 | 1 | 0 | 0 | `examples/COPYING`: MIT License. |
| pillow-heif 0.22.0 tests/images (`https://github.com/bigcat88/pillow_heif`, 0.22.0 sdist; repository `LICENSE.txt`, BSD-style, "Pillow-Heif contributors") | 107 | 95 | 12 | 0 | Image licences not stated per file. Test inputs only. |
| Three files from the earlier download (`sample1.heic`, `shelf-christmas-decoration.heic`, `example.heic`) | 3 | 3 | 0 | 0 | Source and licence not recorded in the earlier run. Treat as unverified. |

Total 387. Of the pillow-heif 107: 81 are HEIF or AVIF images that the cleaner
handles or refuses, 22 are non-HEIF images in `non_heif` (21 PASS as PNG, GIF,
JPEG or WebP; `xmp.tiff` REFUSED as an unknown signature), and 4 are text files
(README and LICENSE) in `avif` and `nokia` folders, refused as unknown.

The pillow-heif files were copied; the originals were not changed.

Real phone-camera files (from pillow-heif's tests; make and model read with
exiftool; SHA-256 of the copy equals the original):

| File | Make, model | SHA-256 | Size | Result |
|---|---|---|---|---|
| `heif_other/pug.heic` | Apple iPhone 13 Pro | 1ddce96766efbfa0f6bdf634bdab26bdeff831393df8d67f4cdc7b7a7afebc67 | 1299081 | PASS |
| `heif_other/arrow.heic` | Apple iPhone 8 Plus | 73f604d7353df4848505a1f45a5517f736857fe047372f95c2f3d671df92c22c | 792052 | PASS |
| `heif_other/empty_icc.heic` | Apple iPhone XS | 8f14e825ed613843930c6ca60835c3b971eb31499fb231050a47b4a8daf3247b | 156055 | PASS |
| `heif_other/spatial_photo.heic` | Apple Vision Pro | ef941d328072a2df034adb3c3b46f41117606bfc8fcc100dff975d31f55ec028 | 1274535 | PASS |
| `heif_special/200MP.heic` | samsung Galaxy S24 Ultra | 4dd7209010986a50b1049e54de47ae2188faef6d548213a9799e11fae1a317c6 | 2407522 | PASS |
| `shelf-christmas-decoration.heic` (dl) | samsung SM-A326B (A32) | fbb59e78fac17ab72331da3f4f650a0aade2e55159ab8ac4390899e297dc9f71 | 1442278 | PASS |
| `heif_special/xiaomi.heic` | Xiaomi M2012K11AG | cb5c7d9131931df4abd9bfe1c3de47617b68d1fae54a1c367fc5981ffea6aeed | 896013 | PASS |
| `heif_other/cat.hif` | Sony ILCE-7SM3 | 3a396202a8bb50c5cccbfd89d3cf6ef0a0fa47794afd785693d882edc2eb30b7 | 2641920 | PASS |
| `heif_other/L_exif_xmp_iptc.heic` | Sony ILCE-7SM3 | 0083645511ffdee8acf04973237272678d3eb2554d77bde2adeeca102c220d51 | 56925 | PASS |
| `heif_special/guitar_cw90.hif` | Sony ILCE-7M4 | f0d5e88be07b9d70a3715218ca612ccf45b126e5b4b42172dce14a62d2099932 | 5156864 | PASS |
| `heif_corrupted/corrupted.hif` | Canon EOS-1D X Mark III | 1d4476c491a56ab3df75194a632f44495edc0a50d104c80a1c9ab8d2ae6a30a3 | 28851 | REFUSED (malformed) |

Other checks on the final outputs:

- Idempotence: all 278 PASS outputs clean again with no change, byte-identical.
- exiftool on all 278 PASS outputs: no GPS, Make, Model, software, author, description or XMP/IPTC group.
- Refusals by reason (107): 85 uncompressed primary (unci); 4 image sequences (moov); 4 compact mini header; 2 AV1 OBU header runs past the item; 2 extent in the trailing bytes (corrupted files, refused rather than cut); 1 extent past its source; 1 primary is a thumbnail (`invalid_id.heic`: `pitm` names item 2, a thumbnail of item 3); 1 zero meta boxes; 1 HEVC NAL length past the data (truncated file); 6 with no known signature (4 text files, the empty `empty.heic`, and `xmp.tiff`).

NOT CHECKED (2): `clap_oversized_ispe_height.avif` and `clap_oversized_ispe_width.avif`
(libheif tests). The cleaner produces output (its `ispe` is kept as it is), but
libheif refuses the source for its size limit (32768), so the pixel gate cannot
compare. Known limit: the cleaner does not refuse these oversized `ispe` values.

Generated files: 17 (the Exif orientation set `exif1..8.heic`, plain HEIC and
AVIF, thumbnail files, alpha and irot/imir variants), made with exiftool,
heif-enc and avifenc. Pixel gate on the final binary: 17 PASS.

Idempotence and exiftool results above cover the 278 real PASS files.

Re-running: `venv/bin/python -I scripts/gates/heif_pixels.py ./mediaclean FILE...`
(the Python must have pillow-heif; without it the gate falls back to
heif-convert and reports ambiguous multi-image files as NOT CHECKED).

## Mutations

Thirteen HEIF mutations in `scripts/gates/mutate.py`, rerun on the final code:
all 13 CAUGHT. They cover the Exif orientation written back as irot/imir,
depth and gain map handling, HEVC SEI and reserved NAL units, item names in
iinf, the iloc offset, the irot reader, the primary thumbnail check, the
trailer check against referenced data, the appended-file split, unlisted
properties and the ICC device field. One trailer mutation survived the first
run; a test with a broken mdat covering picture data now catches it.

## Fuzz

`FuzzHEIF` (`clean/fuzz_heif_test.go`): 60 seconds, GOMAXPROCS=2, on the final
code: no failure.

## Known limits and not done

- Image sequences (`moov`) are refused. Live Photo video is never processed. No
  real Apple Live Photo sample was tested. The Live Photo identifier is not named
  in the allow-list; it is removed only when it sits in a removed item or property.
  Confirm with a real iPhone file before claiming it is gone.
- `mini` headers and uncompressed items are refused.
- Depth and matte auxiliaries are dropped on purpose.
- Thumbnails are dropped. Files made with `heif-enc -t 64` (HEIC and AVIF) still
  decode with libheif after cleaning (checked on the earlier commit).
- Oversized `ispe` values that libheif refuses are kept, not refused (see NOT CHECKED).
- The pixel gate decodes with pillow-heif (libheif's primary item). AVIF goes through
  heif-convert, which writes all visible images; an AVIF with several top-level
  images is NOT CHECKED, never passed.
- A bit flip inside a NAL unit can turn an SEI into a slice (kept), so NAL-internal
  canaries are exempt from the bit-flip check.
- `mat2` cannot load its parsers in this environment, so it is not an independent check.
- Attribution: the brief asked for "Claude Opus 5.6" in commit trailers. The work was
  done by Claude Haiku 5.5, and the trailer says that.
