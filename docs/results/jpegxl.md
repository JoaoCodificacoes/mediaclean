# JPEG XL (naked codestream and container)

Code: `clean/jxl.go` (container and entry points), `clean/jxl_header.go` (codestream header reader), tests `clean/jxl_test.go`, fuzz target `FuzzJXL` in `clean/fuzz_jxl_test.go`, fixtures `clean/testdata/jxl/`, gate `scripts/gates/jxl_pixels.py`, fixture generator `scripts/gates/jxl_named_fixtures.py`, mutations `JPEG XL ...` in `scripts/gates/mutate.py`.

## What the cleaner does

The codestream is never rewritten. The cleaner reads its header, so a file is either cleaned by rebuilding the container around the unchanged codestream, or refused. Orientation is stored in the codestream and is therefore kept.

### Container (`clean/jxl.go`)
Rebuilt from an allow-list: the `JXL ` signature, `ftyp`, `jxll` and one `jxlc` holding the codestream. Parts in `jxlp` are joined in index order into one `jxlc`. Everything else is removed and listed:

| Box | Result | Finding |
|---|---|---|
| `xml ` (XMP or other XML) | removed | KindXMP |
| `Exif` | removed | KindUnknownBlock |
| `jumb` (JUMBF) | removed | KindUnknownBlock |
| `brob` (brotli-compressed box, for example Exif) | removed | KindUnknownBlock |
| `jbrd` (JPEG reconstruction) | removed; it can carry the original JPEG's APP and COM segments. After removal the file no longer reconstructs the JPEG, and the decoded pixels are unchanged | KindUnknownBlock |
| any other box | removed | KindUnknownBlock |

Refused (typed error): a missing signature, a box that overruns the file, two codestreams, `jxlp` parts out of order or missing the last part, a codestream without the FF 0A signature.

### Naked codestream and frame walk (`clean/jxl_header.go`, `clean/jxl_walk.go`)
The codestream is never rewritten. `jxlWalk` reads the image header, the transform data bundle, then every frame header and its table of contents (TOC) in order. Each frame is followed by the next, byte aligned; the frame with `is_last` ends the codestream. The walk returns that end. A naked codestream keeps the bytes up to the end and lists the rest as trailing (`KindTrailing`). A container's `jxlc` is trimmed to the same end, so trailing bytes inside the box are dropped and listed.

The TOC entry count follows libjxl's `FrameDimensions` and `NumTocEntries`: one entry for a single group and pass, otherwise two plus the DC groups plus groups times passes. Group size is 256 for VarDCT and 128 shifted by the frame's group size for modular frames. The upsampling and the DC level (3 bits per level) are applied before the group count.

Frame types handled: regular, DC (progressive DC), reference-only (patches, including custom-size patches), and skip-progressive. The frame fields follow libjxl's `FrameHeader::VisitFields`: `is_last`, blending, animation duration and timecode (only when the image header has an animation bundle), `save_as_reference`, `save_before_color_transform`, the frame name, the loop filter and the extension selector.

A header that carries metadata the cleaner cannot remove is refused:

| Item | Result |
|---|---|
| frame name (any frame) | refused (ErrUnsupported) |
| extra channel name | refused (ErrUnsupported) |
| embedded ICC profile in the codestream | refused, message names ICC |
| custom white point or custom primaries | refused |
| header extensions, loop filter extensions, frame extensions (non-zero selector) | refused |
| intrinsic size, preview | refused |
| permuted TOC (entropy-coded permutation) | refused, message names the permutation |
| extra channels other than Alpha, Depth, SelectionMask, Black and Thermal (SpotColor, CFA, reserved) | refused |
| a frame layout that does not reach the end of the codestream | refused (unsupported, message says so) |
| animation frame with a name | refused (frame name) |

Accepted and walked: animations (the animation bundle and per-frame durations are parsed; partial frames store a blend source even in replace mode, which is read), cropped and offset frames, progressive DC frames, reference-only frames, skip-progressive frames, and orientation (the frame size is the raw size; orientation is kept in the codestream).

Two layout facts were found by walking the cjxl outputs and checked against libjxl's source: the loop filter bundle ends with its own extension selector (`BeginExtensions` in `LoopFilter::VisitFields`), which must be read for every non-default loop filter, and the image header is followed by a transform data bundle (opsin matrix and custom weights) before the byte alignment. Without the first, the parser ends 2 bits early in every non-default loop filter; without the second, the first frame starts at the wrong byte. While the walk was being built, the missing loop filter extension made lossy 40x24 files end after 14 of 379 bytes, and the walk was accepting them. That is the case the exact-end check exists for: a walk that ends before the file end is a misparse, and the cleaner now refuses it or ends exactly.

## Results

Gate (`python3 -I scripts/gates/jxl_pixels.py BINARY FILE...`): djxl decodes the source and the cleaned file to PNG; the pixel chunks (IHDR and the concatenated IDAT) must be identical (the metadata chunks djxl writes from Exif and XMP boxes are not pixels and are ignored). jxlinfo must report the same size, orientation, colour and extra channel lines, and the removed metadata must be gone from the output.

| Set | Files | Result |
|---|---|---|
| cjxl outputs from generated PNG and JPEG sources, sizes 1x1 to 1000x750, plus one 5000x4000 lossy file: lossless, lossy (`-d 1`), `-d 0.5`, `-e 1` to `-e 9`, progressive, alpha, gray, patches, JPEG transcode | 125 | 124 PASS, 1 REFUSED (animation, below), walk end equals file length on all 125 accepted files, a one-byte cut is refused on all 125, appended bytes after the codestream are listed as trailing on 124; on the one JPEG transcode container they are refused as a malformed box |
| animations: cjxl from PIL-generated APNG (5 frames 200x150 with partial 200x19 frames; RGBA; 320x240 gradient), lossless, lossy `-d 1`, `-e 9`, progressive, `--resampling=1` | 16 | 16 PASS (first frame compared by djxl), walk end equals file length on all 16, a one-byte cut refused |
| progressive DC encodings (`-d 1 --progressive_dc=1/2`, `-p`), sizes 40x24 to 1000x750, RGB, RGBA and gray | 10 | 10 PASS, walk end equals file length on all 10 |
| coordinator samples (`ph85`, `prog`, `q90`, `al`, `ll`, `ex`, `jpg`, `tail-q90` with 16 trailing bytes, `perm`) and fixtures | 20 | 17 PASS, 3 REFUSED (permuted TOC, frame name, extra channel name), `tail-q90` trailing bytes listed |

Walk checks (`TestJXLFixturesHeaderChecked`, `TestJXLFrameDCWalked`, `TestJXLTOCEntriesDCLevel`, `TestJXLTrailingBytesDropped`, `TestJXLCutCodestreamRefused`): the walk end must equal the codestream length. Not yet covered: animations from GIF or APNG (APNG is refused, see below), and permuted TOCs.

Pixel gate note: a permuted TOC (`perm.jxl`) and animated APNG output are refused, not walked.

The two named fixtures are written by libjxl's own encoder through its C API (`JxlEncoderSetFrameName`, `JxlEncoderSetExtraChannelName`), so the names are valid for djxl and the refusal is checked against the decoder's view of the file.

Header positions: `TestJXLLoopFilterLayouts` checks six loop filter layouts (all default, gaborish off and on, gaborish custom, EPF with sharpness, weight and sigma tables, EPF with sigma only). Each layout is written after a real fixture's header and the parser must end exactly at the expected bit. Layouts come from reading libjxl's `loop_filter.cc`, so this test checks the parser against that reading, not against an independent decoder.

Fuzz: `FuzzJXL`, three runs, each with an empty cache, 60 s: 2,920,018, 2,516,797 and 2,859,547 executions. No failure, no failing input committed.

Mutations (`MUTATE_ONLY="JPEG XL"`): all CAUGHT, including the walk entries: TOC section sizes not summed, last frame not recognised, loop filter extension not read, trailing bytes kept after a naked or container codestream, DC-level TOC count (caught by `TestJXLTOCEntriesDCLevel`).

## Known limits
- Trailing bytes after the last frame are dropped and listed (`KindTrailing`); this is the walk, not a guess. A codestream that the walk cannot reach to its end is refused.
- Permuted TOCs are refused. The permutation is entropy coded and was not decoded.
- Animations whose frames carry a name are refused (the name cannot be removed). Animations without names are accepted. GIF input could not be generated here (the cjxl build reads no GIF), so GIF-sourced animations are not tested.
- `--resampling` values 2, 4 and 8 are rejected by this cjxl build (v0.7.0), so only `--resampling=1` was tested. The `--photon_noise` option is not in this build, so photon-noise files could not be made.
- The header end (where the TOC starts) is checked against the fixtures, against the loop filter layout test and against djxl decoding each fixture. It is not checked against an independent parser for every layout. A header-extension bit read in the wrong place could be missed. The current fixtures have none.
- Frame names and extra channel names are read after the frame's `is_last` flag, with no CanBeReferenced bit for a last frame. This follows libjxl's `frame_header.cc`. Names were confirmed against the encoder's output (refusal at the right place), not against every encoder.
- Insertion of a name into an existing codestream by bit copying was attempted and does not decode: the TOC starts directly after the frame header (`dec_frame_read.cc`), unaligned, so a rewrite must re-place the TOC bits. That is not implemented; the encoder-written fixtures are used instead.
- The gate compares pixels as PNG chunks. It is not a decoder-independent pixel check for ICC-managed output; both sides use djxl.
- JPEG reconstruction is lost by design (the `jbrd` box is removed).
