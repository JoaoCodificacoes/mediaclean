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

### Naked codestream and codestream header (`clean/jxl_header.go`)
The header is read up to the end of the first frame, then the codestream is kept. A header that carries metadata the cleaner cannot remove is refused:

| Item | Result |
|---|---|
| frame name | refused (ErrUnsupported) |
| extra channel name | refused (ErrUnsupported) |
| embedded ICC profile in the codestream | refused |
| custom white point or custom primaries | refused |
| header extensions (non-zero extension selector) | refused |
| intrinsic size, preview, animation | refused |
| more than one frame, DC frames, reference frames, cropped or offset frames, YCbCr with DC frame | refused |
| extra channels other than Alpha, Depth, SelectionMask, Black and Thermal (SpotColor, CFA, reserved) | refused |

Read and skipped without refusal: image size, bit depth, orientation, alpha channel flag, YCbCr chroma subsampling bits, colour encoding (colour space, transfer function, rendering intent), tone mapping, blending modes, passes, loop filter.

## Results

Gate (`python3 -I scripts/gates/jxl_pixels.py BINARY FILE...`): djxl decodes the source and the cleaned file to PNG; the pixel chunks (IHDR and the concatenated IDAT) must be identical (the metadata chunks djxl writes from Exif and XMP boxes are not pixels and are ignored). jxlinfo must report the same size, orientation, colour and extra channel lines, and the removed metadata must be gone from the output.

| Set | Files | Result |
|---|---|---|
| cjxl and libjxl encoder outputs: lossy, lossless, progressive, alpha, gray, orientation (naked and from a JPEG), XMP and JPEG-recompressed containers, libjxl plain | 11 | 11 PASS, 0 FAIL |
| libjxl encoder output with a frame name (`named_frame_enc.jxl`) | 1 | REFUSED: frame name |
| libjxl encoder output with an extra channel name (`named_extra_enc.jxl`) | 1 | REFUSED: extra channel name |
| progressive DC frames (`rgb_dc.jxl`) | 1 | REFUSED: frame type |

The two named fixtures are written by libjxl's own encoder through its C API (`JxlEncoderSetFrameName`, `JxlEncoderSetExtraChannelName`), so the names are valid for djxl and the refusal is checked against the decoder's view of the file.

Header positions: `TestJXLLoopFilterLayouts` checks six loop filter layouts (all default, gaborish off and on, gaborish custom, EPF with sharpness, weight and sigma tables, EPF with sigma only). Each layout is written after a real fixture's header and the parser must end exactly at the expected bit. Layouts come from reading libjxl's `loop_filter.cc`, so this test checks the parser against that reading, not against an independent decoder.

Fuzz: `FuzzJXL`, three runs, each with an empty cache, 60 s: run 1 3,528,911 executions, run 2 3,757,960, run 3 3,856,305. No failure.

Mutations (`MUTATE_ONLY="JPEG XL"`): 8 of 8 CAUGHT: Exif kept, unknown box kept, jbrd kept, jxlp part order not checked, frame name not refused, extra channel name not refused, loop filter gaborish flag skipped (caught by `TestJXLLoopFilterLayouts`, which first survived because no test had that layout), YCbCr chroma bits short.

## Known limits
- A naked codestream is kept whole. Bytes after its last section are not located, so trailing data after a naked codestream is kept, not checked. Containers are not affected: their box lengths bound the codestream.
- Only the first frame is read. A codestream with more frames is refused, not walked.
- The header end (where the TOC starts) is checked against the fixtures, against the loop filter layout test and against djxl decoding each fixture. It is not checked against an independent parser for every layout. A header-extension bit read in the wrong place could be missed. The current fixtures have none.
- Frame names and extra channel names are read after the frame's `is_last` flag, with no CanBeReferenced bit for a last frame. This follows libjxl's `frame_header.cc`. Names were confirmed against the encoder's output (refusal at the right place), not against every encoder.
- Insertion of a name into an existing codestream by bit copying was attempted and does not decode: the TOC starts directly after the frame header (`dec_frame_read.cc`), unaligned, so a rewrite must re-place the TOC bits. That is not implemented; the encoder-written fixtures are used instead.
- The gate compares pixels as PNG chunks. It is not a decoder-independent pixel check for ICC-managed output; both sides use djxl.
- JPEG reconstruction is lost by design (the `jbrd` box is removed).
