# Matroska, WebM and MKA results (family 1 of the v0.6 swarm)

Scope: Matroska (MKV), WebM and audio-only Matroska (MKA) files, with the `clean` package and the
`mediaclean` CLI. Labels: `WEBM` when the EBML DocType is `webm`; `MKA` when it is `matroska`
and no track is video; otherwise `MKV`. AVI, Ogg, ASF, ADTS and the APE family are not in this
file.

## Per-format table

| Format | Real pass | Real refused | Generated pass | Generated refused | Not checked | Content gate |
|---|---|---|---|---|---|---|
| WEBM | 0 | 0 | 1 | 0 | 0 | packets, decoded video, seek, mkvinfo, idempotence |
| MKV | 9 | 7 | 5 | 0 | 0 | same |
| MKA | 2 | 1 | 9 | 0 | 0 | same |

Real = 19 files from samples.ffmpeg.org (folder `Matroska/`): 11 pass, 8 refused, 0 fail.
Generated = 15 files built here (mkvmerge and ffmpeg, with tags, chapters, attachments, ASS
subtitles and fonts, codec private comments, and H.264/H.265 with SEI): 15 pass, 0 fail.
Labels come from `mediaclean --inspect`: MKA is a Matroska file with no video track.

## Refusals (with reasons)

| File | Reason | Why it is refused |
|---|---|---|
| Mushishi24-head.mkv, RA_missing_timestamps.mkv, atlantis405-test.mkv, h264-TTA.mkv, mkv_no_stream_found.mkv, wmaproEOF.mkv | Segment runs past the end of the file | Truncated copies (sizes are exact powers of two). Cleaning would drop the missing part silently. |
| rm-in-mkv.mkv | a Cluster runs past its parent | Truncated inside a Cluster. Frames would be lost. |
| sample_44_2_16_TTA.mka | element B6 runs past its parent (after the last Cluster) | ffmpeg recovers a 93 KB audio packet from the unreadable bytes after the last Cluster, so they hold real audio. Dropping them failed the packet gate. Refused. |
| unit test: encrypted track | ErrEncrypted | Cannot be checked. |
| unit test: track operation or overlay | ErrUnsupported | Combines tracks; not handled in this version. |
| unit test: laced video block | ErrUnsupported | Frame boundaries of laced video are not checked. |
| unit test: two Segments | ErrUnsupported | Only one Segment is handled. |

Exiftool's `Matroska.mkv` test image (507 bytes, its Segment claims 17.9 MB) is refused for the
same reason.

## Decisions (recorded for the coordinator's decisions.tsv)

- **Attachments.** Every attachment is removed and listed, except a font attachment (MIME type font/,
  application/x-font*, application/x-truetype-font, application/vnd.ms-opentype, application/font*)
  when the file has an ASS or SSA subtitle track. Those fonts are kept and listed as Kept, because
  the subtitles need them. The font's file name is kept. Evidence: `TestMatroskaASSKeepsFontsAndStyles`,
  `TestMatroskaFontsAreDroppedWithoutSubtitles`; real file `ticket-a_aac.mkv` (cover JPEGs and a font
  removed, packets of the tracks identical).
- **Tags, Chapters, Title, DateUTC, SegmentUUID and linked UIDs, track names, codec names, attachment
  links, Void, CRC-32, unknown elements** are removed and listed by kind.
- **Writing and muxing application** are replaced by the fixed value `mediaclean` (both fields are
  mandatory). A different value is listed as removed.
- **Track UID** is replaced by the track number (unique, non-zero, no other reference is kept).
- **SeekHead and Cues** are rebuilt from the output. Cluster offsets are patched after every cluster
  is placed (eight-byte fields, so sizes do not move). A cue that points at a missing cluster is
  dropped and listed. Cue relative positions and cluster Position and PrevSize are dropped
  (they count children that are changed).
- **Block additions and frames** are copied byte for byte. Block additions are kept and listed,
  because they can hold alpha or HDR side data needed for display.
- **Codec setup data.** Vorbis (CodecPrivate): the comment header keeps its place with an empty vendor
  string and no comments. FLAC: only STREAMINFO is kept. ASS and SSA: the `[Script Info]` title,
  author, editor and timing fields are removed; styles and rendering fields stay. AVC and HEVC:
  the SEI units in the avcC or hvcC arrays are neutralised by the MP4 code. Other codecs' setup data
  (Opus head, AAC config, VFW headers) is kept and listed.
- **H.264 and H.265 SEI** in blocks is neutralised with the MP4 code. The length of each NAL unit
  and of each block is unchanged; decoded frames are identical (checked with ffmpeg).
- **Other video codecs** (VP8, VP9, AV1, MPEG-4 Part 2) are copied and listed as Kept: their in-stream
  metadata is not inspected.
- **Unreadable data** anywhere is an error (refused). Nothing is dropped silently.

## Gates

- Unit tests (`go test ./clean -run Matroska`): canaries planted in every field that holds text
  (Info, Tracks, Tags, Chapters, Attachments, Cluster blocks, SEI, avcC, Vorbis and FLAC CodecPrivate,
  ASS header, Cues, trailing bytes); unknown-size Segment and Cluster; Cues before clusters; SeekHead
  and cue targets checked by byte offset; hostile inputs (every truncation length, 2000 random bit flips);
  idempotence; damaged Cluster and unreadable tail refused.
- Fuzz (coverage-guided, built with `-fuzz=Fuzz`, fresh cache, 60 s per run): 182,909, 836 and 224,272
  executions in the first three runs; 495,270 and 500,895 in two repeats. No failure. The 836-execution run
  is the fuzzer minimising new inputs (default up to 60 s per input, during which the counter stands still);
  the same target ran 500,895 executions in a repeat.
- Content gate (`scripts/gates/matroska_check.py`): per kept stream, ffmpeg `-c copy -f framemd5` is
  identical (where packet bytes changed by SEI removal, the decoded frames are identical); the same from
  0.5 s (seek); mkvinfo reads the output; ffmpeg reports no new decoder errors; canary absent; cleaning
  the output again gives the same bytes. Attachments and attached pictures are not compared (they are
  not kept).
- Mutations (`scripts/gates/mutate.py`, Matroska entries): 10 of 10 caught.
- Self-test of the gate: `python3 -I scripts/gates/matroska_check.py --selftest CLI FILE` (one changed
  byte, a truncated output, and a planted canary must each be caught).

## Known limits

- AV1 metadata OBUs and VP9 or MPEG-4 Part 2 user data are copied, not inspected (listed as Kept).
- Laced video blocks, 3-byte NAL length fields and encrypted content are refused.
- Attachment file names, track language tags and the ProjectionPrivate block are kept.
- Only one Segment per file. Files with two Segments are refused.
- Unreadable tails are refused, even when most of the file is readable (see sample_44).
- Seven refused files are truncated copies (or cut inside a Cluster) and one has unreadable bytes
  after its last Cluster. They cannot be cleaned without guessing, so they are refused.

## Corpus rows (for docs/corpus-manifest.tsv)

Source: samples.ffmpeg.org, folder `Matroska/`. Files are FFmpeg test samples; no licence is stated
per file. They are downloaded to a git-ignored cache and never committed.

| sha256 | bytes | file | status |
|---|---|---|---|
| 722b54fb8206199906e563cad6bbc0aa69c75da8e9b7b46ec0b06f14ff69bd24 | 1798640 | Mushishi24-head.mkv | refused (truncated) |
| 560d17fcd41bee14ab929b43f3863757ce36c6beeed214f53f49f9f02abee791 | 5242880 | RA_missing_timestamps.mkv | refused (truncated) |
| 13d19d96cc44aebc1d4156d56b4d0ee702cc3e017eb768586728733489c7e9d0 | 10485760 | atlantis405-test.mkv | refused (truncated) |
| c24f7747ecfbc078f22173b9cdab31e3a09c1babfee1af0e916440b598efd5f8 | 2391695 | bug669-simpleblocks.mkv | pass |
| 2cdcbd67afae4685ec46fc27d10857b8bc86483fcdd6e44206b617a6e9dbd8e2 | 2393331 | bug669-withoutsimplebl.mkv | pass |
| 621554b828544998d00aa23f8eb227ccbebb5be3215157ca501b6a7dee7eebc9 | 3145728 | h264-TTA.mkv | refused (truncated) |
| 3c39c9bbec8202f75ec8fabb7eb97384cce5661314c2f6838d0fbaf362b733eb | 4194304 | mkv_no_stream_found.mkv | refused (truncated) |
| 8fe74219cd29b9dc9114ad1dc6eec778f0f39b2428c46a6d6936191c9c7d2ea1 | 12369807 | multiple_tracks.mkv | pass |
| 565dc872c154cb5a28b8e768bf00c917a001f26569c2024bd9666979fd50e14f | 6271427 | nested_tags.mka | pass |
| fd53f8bc18ce774990a2f47f93a771156238fccf6080d6d38753edfd72221c0c | 6271426 | nested_tags_lang.mka | pass |
| 8dae09995db32eb3924776f0b5bc15650148a79079aa46b92cc1f726964a9c6e | 1048576 | rm-in-mkv.mkv | refused (cluster cut short) |
| ac79afb85942639b70d66ce170ece58554f794c127e06253bc2bf48102f3aef8 | 5993060 | rv20.mkv | pass |
| 21291805673ed20348f4cb2fa972c1b42885c62ca05a013b2b7c61ef1f718dac | 2269125 | sample_44_2_16_TTA.mka | refused (unreadable tail holds audio) |
| dba47411b805d4c8a4fe0e2cae5f0c8e26742fb93f744110d3f17992027799ce | 8364522 | switzler084d_dl.mkv | pass |
| 43eeb78495817713ebb6b770a971590adc7e518870aa2d79e71d85556177c5f0 | 10128128 | theora.mkv | pass |
| 78bd7b21782469188c5cd0b2b75a052b2a0886acb95f866988f09d1ab437736a | 6580813 | ticket-a_aac.mkv | pass |
| 400c74173b70ff323f05fcc851a6e4692c058423a3f6a4b17cd627ea5a408a26 | 5431806 | vorbis-audio-switch.mkv | pass |
| 25e1d4f36c1df4bd12c25967b4aef0304fa06a0d2b9085e83ccc8b9b8cc058d6 | 10485760 | wmaproEOF.mkv | refused (truncated) |
| aa523ddb51f26a87cb56b97870c9cca391af1bc4c3e9582550a5896bc833ff15 | 20619486 | x264_no-b-frames.mkv | pass |

Reproduce: `go build -o mc ./cmd/mediaclean`, then
`python3 -I scripts/gates/matroska_check.py "$PWD/mc" /path/to/corpus/*.mkv`.

## Frame rules added in the AVI review

Motion JPEG (V_MJPEG, and VFW tracks with MJPG) frames are cleaned with the JPEG cleaner, keeping the
AVI1 segment; MPEG-4 Part 2 (V_MPEG4/ISO/ASP and VFW tracks with an MPEG-4 fourcc) frames lose user
data, except the DivX, XviD and Lavc encoder names that decoders need. Unit test
`TestMatroskaVideoFrameMetadataIsRemoved`; ffmpeg-generated MJPEG and MPEG-4 files pass the gate.
These tracks were previously copied with a finding only. Fuzz: FuzzMatroska, coverage-guided, fresh
cache, three runs of 60 s (see the fuzz line above); no failures.
