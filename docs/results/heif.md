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

- Exif, XMP (`mime`), `jumb`/`uri ` (C2PA) items and properties, `thmb` thumbnails.
- Depth maps and matte/disparity auxiliary images (they describe more of the scene than the picture).
- ICC profiles (`prof`/`rICC`) are scrubbed of device fields, or dropped (see `DropColorProfile`).
- Unknown `meta` children, `udes`, and any property not on the allow-list.
- Filler, reserved and unspecified HEVC NAL units; HEVC SEI types other than the
  allow-list (`0, 1, 19, 132, 137, 144`), and types 4 and 5 except where
  `removableSEI` keeps HDR10+ or ATSC data.
- AV1 metadata OBUs other than types 1, 2, 3 (type 4 T.35 user data, 5 timecode, padding 15 removed).

## Orientation

Exif orientation (1 to 8) is turned into `irot` and `imir` on the kept picture,
and the Exif is then removed. `irot` is counter-clockwise quarter turns. `imir`
axis 0 is top-to-bottom and axis 1 is left-to-right; this was checked against
libheif 1.17 (avifenc `--imir` help) and against the decoded output. If the
picture already has `irot`/`imir` and Exif disagrees, the existing transforms
win and the conflict is reported as `KindOrientation`. `clap` together with an
Exif orientation is refused.

## Refusals and reasons

Counts from the corpus run (below). The four `mini` files were re-run with the
final binary and now get the mini reason; the first run reported them as
"no moov box".

| Reason | Files |
|---|---|
| `kept item N has type "unci"`: uncompressed items are not supported | 85 |
| HEIF image sequences (`moov`) are not supported yet | 3 |
| compact HEIF header (`mini`) is not supported yet | 4 |
| `AV1 OBU header runs past the item` (libheif malformed-test file) | 2 |
| `item N extent runs past its source` (libheif malformed-test file) | 1 |

## Pixel gate

`scripts/gates/heif_pixels.py CLEANER FILE...`. The cleaner runs on a copy. The
source and the cleaned output are decoded with `heif-convert` (libheif), which
applies `irot`/`imir` itself. If the source has no transforms and has an Exif
orientation, the orientation is applied to the source as PIL does. The pixels of
the two decodes must be equal, and the sizes must match. Each file gets PASS,
FAIL, REFUSED (with the cleaner's message) or NOT CHECKED (the source does not
decode, so nothing is compared). A missing tool is never a pass.

Negative controls (run in the scratchpad, not in the repo): raw input as the
output fails; orientation 6 compared with orientation 1 fails; orientation 6
compared with orientation 8 fails.

## Corpus

Real files come from two public sources. Only local test inputs; never
redistributed; never executed.

| Source | URL | Files | Licence note |
|---|---|---|---|
| AOM av1-avif test files | `https://github.com/AOMediaCodec/av1-avif/archive/refs/heads/master.tar.gz` (archive not kept; per-file SHA-256 are in the run output) | 172 | Link-U and Apple folders: CC BY-SA 4.0 (their `LICENSE.txt`/`license.txt`). Netflix folder: Netflix copyright and licence file in the folder. Microsoft: `ReadMe.md`. |
| libheif tests and examples | `https://github.com/strukturag/libheif/archive/refs/heads/master.tar.gz` | 105 | Licence not verified in this run. Test inputs only. |

The libheif archive kept on disk: SHA-256 `e73eca2500618e40b0eaf3253bfa5970de18743636e9569934ed6721386d53e3`, 2371680 bytes.
The libheif `examples/example.heic`: 718114 bytes.

Real files, 277 in total:

| Result | AOM (172) | libheif tests (102) | libheif examples (3) | Total |
|---|---|---|---|---|
| PASS (pixels equal, idempotent, no exiftool private tags) | 170 | 6 | 3 | 179 |
| REFUSED | 2 | 93 | 0 | 95 |
| NOT CHECKED (source does not decode with libheif) | 0 | 3 | 0 | 3 |

The three NOT CHECKED files are libheif's own invalid inputs (`meta_size_zero`,
`clap_oversized_ispe_height`, `clap_oversized_ispe_width`); the source decoder
refuses them too.

Generated files: 17 (Exif in all eight orientations, planted with Make, Model,
GPS, ImageDescription and XMP canaries, made with exiftool; plain HEIC and AVIF
made with heif-enc and avifenc; thumbnail files; alpha and irot/imir variants).
Pixel gate: 17 PASS. Canary `CANARY7731` text is gone from every cleaned file
(`exiftool` shows no GPS, Make, Model, description or XMP group in the outputs).

Re-running the corpus: put the files in a directory, then
`python3 -I scripts/gates/heif_pixels.py ./mediaclean FILE...` for each file.

Idempotence: for all 179 PASS outputs, cleaning again removes nothing and the
bytes are identical.

Hostile input: `FuzzHEIF`, 60 seconds, GOMAXPROCS=2, no failures. Every
truncation and every single-bit flip of a generated file is also tested.
Known limit: a bit flip inside a NAL unit can turn an SEI into a slice, which
must be kept, so NAL-internal canaries are exempt from the bit-flip check.

## Mutations

The ten HEIF mutations in `scripts/gates/mutate.py` are all caught by the tests:
orientation not written, depth kept, gain map dropped, HEVC user-data SEI kept,
reserved NAL kept, item name kept, iloc offset off by one, irot angle inverted,
unlisted property kept, ICC device field not scrubbed.

## Known limits and not done

- Image sequences (`moov`) are refused, so Live Photo video is never processed. No real Apple Live Photo sample was tested. The Live Photo identifier is not named in the allow-list; it is removed only when it sits in a removed item or property (for example Exif). Confirm with a real iPhone file before claiming it is gone.
- `mini` headers are refused. Uncompressed items are refused.
- Depth and matte auxiliaries are dropped on purpose.
- Thumbnails are dropped. Files made with `heif-enc -t 64` (HEIC and AVIF) still decode with libheif after cleaning (checked).
- The corpus run used a binary built before the last three commits (codec-config reporting, `iloc`/`ipma` entry bounds, the mif2/mif3 brands). The 17 generated files and a 30-file sample were re-checked with the final binary. A full corpus re-run is still needed.
- `mat2` cannot load its parsers in this environment, so it is not an independent check.
- The HEIF `verify.sh quick` run: the GIF test `TestGIFAreaLimit` failed once under the race detector at system load about 20 (time budget). It passes alone in 2 seconds and is not touched by this branch.
- Attribution: the brief asked for "Claude Opus 5.6" in commit trailers. The work was done by Claude Haiku 5.5, and the trailer says that.
