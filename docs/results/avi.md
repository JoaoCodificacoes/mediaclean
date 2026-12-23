# AVI results (family 3 of the v0.6 swarm)

Scope: RIFF AVI files, including OpenDML (AVIX continuation segments, indx and ix index structures)
and the legacy idx1 index. The cleaner keeps an allow-list of chunks and rebuilds the file. Frames
are cleaned by their codec; every index field that holds a file offset or a frame size is rewritten
from a map of old to new positions.

## Counts

| Set | Pass | Refused | Fail |
|---|---|---|---|
| Real public files (12) | 9 | 3 | 0 |
| Adversarial files from the review (9 AVI files) | 7 | 2 | 0 |

Real files were checked with `scripts/gates/matroska_check.py` (ffmpeg framemd5 of every kept
stream, seek at 0.5 s, idempotence). The seek check compares packets; where packet bytes changed
(cleaned frames), it compares decoded frames from 0.5 s instead. Real files carry no planted canary.

## Real files

Pass (9): AV36_1.AVI, Mansha.avi, avi-textinfo.avi, avi-textinfo2.avi, dance1.avi, empty.avi,
jp3.avi, broken_index1.avi, lotr-ac3-g.avi. broken_index1.avi carries a DivX encoder string that the
decoder needs; it is kept (see Decisions). lotr-ac3-g.avi has MPEG-4 user data, which is removed; the
decoded pictures are identical.

Refused (3): 2-audio-streams.avi, bivx-sm.avi, dv-avi-test.avi. Each RIFF header declares far more
data than the file holds (the copies are cut short); cleaning would drop the missing part silently.

## Adversarial files (review of 772acf3)

| File | What it tests | Result |
|---|---|---|
| frame.avi | Exif and comment segments in Motion JPEG frames | Canary absent; AVI1 kept; decoded frames identical (PASS) |
| mj.avi | Motion JPEG base file | PASS |
| h4.avi | H.264 encoder SEI (user data) | SEI replaced by filler of the same length; decoded frames identical (PASS) |
| xv.avi | MPEG-4 frame with an encoder string (Lavc) | String kept (decode changes without it); PASS |
| avih.avi | reserved bytes in the main header | Zeroed; canary absent; PASS |
| strf.avi | bytes after the video and audio format | Dropped; canary absent; PASS |
| strh.avi | bytes after the 56-byte stream header | Dropped. The input is misparsed by ffmpeg (its first stream reads as "unknown"); the cleaned file parses as video and audio, and its decoded video equals that of mj.avi. The gate's stream-count check cannot judge this file, so it reports FAIL for that reason. |
| stream9.avi | frames of a stream with no strl list | Refused, malformed (ErrMalformed) |
| text.avi | a text stream's data chunk (01tx) | Refused, not a frame (ErrUnsupported) |
| deep.avi | a 10.8 MB list with 900,000 entries | Refused, entry budget (ErrLimit) |

## Decisions

- **Frames by codec.**
  - Motion JPEG (MJPG, MJPEG, AVDJ, AVRn): the JPEG cleaner runs on each frame with the AVI1 APP0
    segment kept (`cleanJPEGFrame`). Huffman tables may be absent; the decoder uses the standard ones.
    Comments, Exif and other APPn segments are removed.
  - MPEG-4 Part 2 (XVID, DIVX, DX50, MP4V, and others): user data (start code 00 00 01 B2 up to the next
    start code) is removed. Exception: user data that is exactly an encoder name the decoders need
    is kept and listed: `DivX<n>b<n>p?`, `XviD<4 digits>`, `Lavc<digits and dots>`. The exception is
    kept only where removal changes decoded frames; measured: removing `Lavc60.31.102` (xv.avi)
    and `DivX503b696p` (broken_index1.avi) changed the decoded frames, so both are kept. No XviD
    sample was available to measure; that pattern is implemented but not tested against a real file.
  - H.264 and H.265 (Annex B): SEI units are neutralised with the same rule the ISO and Matroska
    cleaners use (`neutraliseSEI`). A unit whose messages are all removable becomes filler of the same
    length. A unit that also holds messages the picture needs is kept and listed; that is the one gap:
    it is not split message by message.
  - Other video codecs: frames are copied and listed (per codec, once per file), not inspected.
  - Audio: frames starting with an ID3 tag are refused. Unknown format tags are copied and listed.
  - Palette change chunks (##pc) are copied; they carry no metadata.
- **Frame size changes** (MJPEG and MPEG-4 cleaning): each idx1 entry and each ix entry gets the new
  size (the ix non-keyframe bit is kept). dwMaxBytesPerSec and dwSuggestedBufferSize are not changed:
  smaller frames keep them valid upper bounds.
- **Headers.**
  - avih: the 16 reserved bytes are zeroed.
  - strh: trimmed to its 56 bytes (48-byte old headers are kept); the language code is cleared and
    reported. Priority is kept.
  - strf, video: BITMAPINFOHEADER plus palette is kept. Bytes after it are codec extradata: MPEG-4
    extradata goes through the user data rule; codecs that ignore extradata (MJPEG, raw RGB and YUV)
    have it dropped and listed; any other codec's extradata is refused.
  - strf, audio: the WAVEFORMATEX with its cbSize extension is kept; bytes after it are dropped and listed.
- **Padding.** JUNK in headers and movi is removed and listed; zero-filled JUNK in movi is kept (index
  offsets may point into it). Pad bytes after odd-sized chunks are always written as zero.
- **Index structures.** idx1 offsets are absolute or relative to the movi fourcc, decided per entry.
  "rec " entries point at a LIST header; "7Fxx" entries point at ix chunks, and unused "7Fxx" slots
  (offset 0) are left as they are. A partial entry at the end of idx1 is dropped and listed.
- **Metadata chunks** (INFO, strn, strd, IDIT, ISMP, ID3) are removed and listed; INFO text tags are
  reported one by one.
- **Trailing bytes after the last RIFF** are dropped and listed.
- **Unknown chunks**: unknown top-level and header chunks are dropped and listed; an unknown chunk in
  movi is refused.

## Matroska (same rules, applied to blocks)

The Matroska cleaner now applies the MJPEG and MPEG-4 frame rules to V_MJPEG, V_MPEG4/ISO/ASP and
VFW tracks whose BITMAPINFOHEADER compression is MJPG or MPEG-4 (`mkvCleanFrameBlock`). Before this,
those frames were copied with only a finding. H.264 and H.265 in Matroska were already handled.

- Unit tests: `TestMatroskaVideoFrameMetadataIsRemoved` (canary in JPEG comment and Exif, and in
  MPEG-4 user data; frame count unchanged).
- ffmpeg-generated files: mjpeg.mkv (PASS: packets changed, decoded frames identical; seek and
  idempotence pass); mpeg4.mkv (PASS: unchanged packets, decoded frames identical).

## Gate and tests

- Canary: `TestAVIRemovesCanaryEverywhere` (strn, strd, INFO, both JUNK kinds, IDIT, ISMP, trailing
  IDIT, and a non-zero JUNK in movi). All adversarial outputs above have zero canaries left.
- Frame rules: `TestAVIRemovesMPEG4UserData`, `TestAVINeutralisesH264SEI` (exact filler bytes),
  `TestAVIMJPEGFrameMetadataIsRemoved` (AVI1 kept, comment and Exif removed, scan kept).
- Structure: `TestAVIRefusesFrameWithoutStream`, `TestAVIAudioID3IsRefused`,
  `TestAVIStreamLanguageIsCleared`, `TestAVIOddChunkPadIsWrittenZero`.
- Index: `TestAVIKeepsFramesAndIndexValid` checks frames and every idx1 entry, relative and absolute,
  with a movi JUNK ahead of the frames so offsets move.
- Idempotence, hostile input, truncated file: `TestAVICleanIsIdempotent`,
  `TestAVIHostileInputIsRefused`, `TestAVIRefusesTruncatedFile`.
- Fuzz: see the fuzz section below.
- Mutations: see the mutation section below.

## Fuzz (coverage-guided, fresh cache, three runs of 60 s per target)

Built with `go test -c -fuzz=Fuzz`, so the coverage guidance is on. Each run used a new, empty fuzz
cache and a copy of the package, with `-test.fuzzminimizetime 0`. FuzzAVI (after the MPEG-4 list gained
M4S2 and MP4S): 475,542, 382,702 and 462,470 executions, 247 to 553 new coverage inputs. No failures, no
regression seeds needed. Earlier counts (with the minimiser on, and before this change) are not reported.

MPEG-4 Part 2 FourCCs handled by the user-data rule: XVID, DIVX, DX50, MP4V, FMP4, 3IVX, 3IV2, MP42,
M4S2 and MP4S. The change is in `aviIsMPEG4`; it applies to the AVI and ASF cleaners alike.

## Mutations

`scripts/gates/mutate.py` with `MUTATE_ONLY=AVI`: 9 of 9 CAUGHT. Entries: strn kept; truncated RIFF
accepted; MPEG-4 user data kept; H.264 SEI kept; H.264 SEI not neutralised; Motion JPEG frames not
cleaned; non-zero movi padding kept; frame sizes not rewritten in idx1 (caught by
`TestAVIIndexSizesFollowFrameCleaning`, added after the first run survived); index offsets not rewritten.

## Known limits

- H.264 and H.265 SEI units that mix removable and needed messages are kept as they are, not split.
- MPEG-4 encoder strings: only DivX, XviD and Lavc patterns are recognised; XviD is not tested on a
  real file.
- Not handled and refused: codec extradata of H.264, H.265 and unknown codecs (avcC, hvcC layouts in
  AVI strf are not cleaned).
- Other video codecs (for example DV, HuffYUV) are copied with a finding; their in-stream metadata is
  not inspected.
- Three of the 12 real files are truncated and refused. No complete copy was fetched.
- ASF/WMV, raw ADTS and the APE family are not in this file.
